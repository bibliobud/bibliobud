# BiblioBud design

The one design document. Keep it short and true: when the code and this
page disagree, fix whichever is wrong in the same change.

It records current decisions, not fixed rules. If something here looks
wrong, argue for a change; the maintainer decides. See `CLAUDE.md`.

## Goals for v1

- Scan an ISBN barcode in the browser and add the book to your library.
- Track reading status, rating and notes per book, and every time you read it.
- Record physical copies you own.
- Organize with user-defined shelves and tags.
- Import a GoodReads or Hardcover CSV export; export everything as JSON.
- Self-host as one binary or one container, with no external services.

Not in v1: hosted mode and billing, PostgreSQL, reviews, follows, public
profiles, book clubs, OpenAPI.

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
cmd/bibliobud/       main: config from flags and env, open DB, wire handlers, serve; backup command
internal/
  db/                open SQLite, run migrations, back up; migrations/*.sql
  auth/              users, password hashing, sessions, middleware
  books/             Book type, ISBN normalization, Open Library client
  library/           user_books, copies, shelves, tags
  importer/          import: shared apply step, CSV helpers, upload reading
    goodreads/       Goodreads CSV parser
    hardcover/       Hardcover CSV parser
  web/               HTML handlers; templates/ and static/ embedded
  api/               JSON handlers under /api/v1
  routing/           id parsing (ParseID) and 405 Allow lookup, shared by web and api
  realip/            client address and scheme behind trusted proxies
  deadline/          request body and large-transfer deadlines
test/container/      smoke test of a built image, through docker and HTTP
```

`web` and `api` call into `auth`, `books`, `library` and `importer`.
`auth`, `books` and `library` hold the SQL and the rules; `importer` holds
no SQL and calls `books` and `library`. The handlers only parse requests
and render responses.

Files that hold the same feature have the same name in each package:
shelves and tags are in `shelves_tags.go` (`library`, `web`, `api`), and
imports in `import.go` (`books`, `web`) or, with the export,
`import_export.go` (`library`, `api`).

The other imports between these packages:

- `cmd/bibliobud` imports nearly all of them: it builds the services,
  hands them to `web` and `api`, and installs the `realip` and `deadline`
  middleware.
- `library` uses `books` for the `Book` type and for reading `books`
  columns in its joins.
- `auth` uses `realip` for the client address (rate limits) and scheme
  (`Secure` cookies).
- `importer` uses `deadline` to allow uploads more time. Its two parsers
  import it, `books` and `library` for the types they fill in.
- `web` uses `routing`, `realip` for the plain-HTTP warning, and `deadline`
  for timed-out imports.
- `api` uses `routing`, and `deadline` for the export and for timed-out
  request bodies.

`db`, `books`, `routing`, `realip` and `deadline` import none of the
others. For one request traced through the code, see "How the code fits
together" in the README.

## Data model

```
works        id, created_at
books        id, work_id, isbn13 (unique, nullable), title, authors, publisher,
             published_year, page_count, cover_url, source,
             openlibrary_work, created_at
users        id, username (unique), email (unique, nullable), password_hash,
             is_owner (true for at most one), created_at
sessions     token_hash (pk), user_id, created_at, expires_at
user_books   user_id, work_id, book_id, status, rating, notes, added_at
                                          pk (user_id, work_id)
readings     id, user_id, work_id, started_on, finished_on
copies       id, user_id, work_id, book_id, format, condition, signed, acquired_on, notes
shelves      id, user_id, name, position  unique (user_id, name)
shelf_books  shelf_id, user_id, work_id, added_at
                                          pk (shelf_id, work_id)
tags         id, user_id, name            unique (user_id, name)
book_tags    user_id, work_id, tag_id     pk (user_id, work_id, tag_id)

openlibrary_works     id, title, authors, author_ids, editions
openlibrary_editions  id, work_id, place, from_list, isbn13, title, author_ids,
                      several_works, publisher, published_year, page_count, format, language,
                      cover_url, fetched_at
```

The last two are [the local copy of Open Library](#the-local-copy-of-open-library).
No other table refers to them.

Rules:

- **A work is the book in the general sense; a `books` row is one edition
  of it.** Every edition belongs to one work. A library entry, its shelves
  and its tags are for the work, so someone with several editions of a book
  has one entry. Each copy is of one edition. In the code, the URLs and the
  API, "book" and `book_id` always mean an edition. A new edition gets a
  work of its own until someone groups it (see "Editions and works").
  Grouping is only in the API so far; the pages for it are
  [#84](https://github.com/bibliobud/bibliobud/issues/84).
- **A work has no title or cover of its own.** `user_books.book_id` is the
  edition an entry shows: the first one the user added, until they choose
  another. It need not be one they own, so a book can be tracked without a copy.
- **`books` is shared.** There is one row per edition, and every user
  points at it. ISBN-10 input is normalized to ISBN-13. Books without an
  ISBN (some imported rows) are allowed.
- **Users never edit `books`.** The table is a local archive and cache of
  book metadata, filled from Open Library, imports and manual entry.
  Manual entry and import add rows but never change existing ones, and
  the API has no route to update or delete a book. The one exception is
  `work_id`, which grouping changes. Anything a user
  wants to record about a book goes on their own rows (`user_books`,
  `copies`, shelves, tags).
- **`user_books` is the anchor.** A work is "in your library" when this
  row exists. Adding a reading, copy, shelf or tag creates it if it's
  missing, as does setting a status, rating or notes.
- **`status`** is one of `wanted`, `reading`, `read`, `dnf`, or null.
- **A reading is one time someone read a work,** with a start and a finish
  date that can both be empty. Readings are the history; the status says where
  the person is now. Neither is worked out from the other: "read" with no
  readings means that nobody recorded when. A reading doesn't say whether the
  book was finished.
- **Owned is derived.** You own a book when at least one `copies` row
  exists for it. There is no "owned" status.
- **Shelves are entirely user-defined.** There are no system shelves, and
  a book can sit on any number of them.
- **Tags label the (user, work) pair,** across shelves and status.
- **Deletes are hard deletes.** Removing a book from your library removes
  its status, rating, notes, readings, shelf entries, tags and copies. Only a
  [backup](#backups) can bring them back.

## Schema notes

The schema is the files in `internal/db/migrations`, in order:
`0001_init.sql` creates the tables, `0002_owner.sql` adds
`users.is_owner`, `0003_works.sql` adds `works` and rebuilds the tables
that use it, `0004_decimal_ratings.sql` turns whole ratings into decimals,
`0005_openlibrary.sql` adds the local copy of Open Library, and
`0006_readings.sql` moves the two dates of an entry to its first reading.
`0003` gave every book stored until then a work with the book's own id; later
ids don't match.

**Portable SQL.** Migrations and queries use only SQL that is valid on
both SQLite and PostgreSQL, so a later Postgres port changes the driver,
not the queries. SQLite-specific settings live in Go in `internal/db`.
Don't use `STRICT`, `WITHOUT ROWID`, `AUTOINCREMENT`, `COLLATE NOCASE`,
`GLOB`, `json_*`, `date()`, `strftime` or `PRAGMA` in SQL. Do use
`$1, $2, …` placeholders, `INSERT … RETURNING id` (not `LastInsertId`) and
`INSERT … ON CONFLICT … DO UPDATE` for upserts. The one known difference is
id columns: `id INTEGER PRIMARY KEY` is SQLite's auto-assigned row id, and
on Postgres it would be `GENERATED BY DEFAULT AS IDENTITY`.

**Types and conventions.**

- Timestamps (`created_at`, `added_at`, `expires_at`) are `TIMESTAMP`,
  `NOT NULL` with no SQL default: Go passes a `time.Time`. The driver
  stores times in UTC as `2006-01-02 15:04:05.999999999+00:00`, so they
  sort as text in time order. They scan back into `time.Time`.
- Calendar dates (`started_on`, `finished_on`, `acquired_on`) are `DATE`.
  Pass them as `YYYY-MM-DD` strings, and scan them into `time.Time`.
- Optional text is `NOT NULL DEFAULT ''`. Optional numbers and dates are
  `NULL`. `signed` is `BOOLEAN`. The exception is `users.email`: it is
  optional and unique when present, so a missing email is `NULL`, never
  `''`, and any number of users can have none.
- `books.authors` is a JSON array of names in a `TEXT` column.
- `sessions.token_hash` is the hex SHA-256 of the token (64 characters).
- Checks that SQL can't express portably are done in Go: ISBN-13 digits
  and checksum, valid dates, and well-formed `authors` JSON.

**Values.**

- `status`: `wanted`, `reading`, `read`, `dnf`, or `NULL`.
- `rating`: a decimal above 0, up to 5, or `NULL`. It is kept exactly as it
  was given, so 3.7 is fine. Only the pages turn it into half stars and
  cut long decimals (`stars`, `ratingChoices` and `ratingText` in
  `internal/web`). GoodReads' 0 means unrated and
  becomes `NULL`. The column is `DOUBLE PRECISION`: PostgreSQL's `REAL` is
  less exact.
- `books.source`: `openlibrary`, `manual`, `goodreads` or `hardcover`. SQL
  only requires it to be non-empty; `books` checks the allowed values in Go,
  so a new importer needs no schema change.
- `books.openlibrary_work` is the id of the work Open Library files the
  edition under, or `''`. It is on the edition because one of our works can
  hold editions from several of theirs. It only suggests what belongs
  together (see "Matches"). Editions stored before it was filled have `''`.
- `copies.format` and `copies.condition` are free text in the schema. The
  library package decides the allowed values.
- `users.is_owner` is true for at most one user: the unique index
  `users_owner_key` holds only owners (`WHERE is_owner`).
- `isbn13` is unique but nullable, and any number of books can have no ISBN.
- Usernames and emails are unique ignoring case, through unique indexes on
  `lower(...)`. Shelf and tag names are unique per user ignoring case.
  Look them up with `lower(col) = lower($1)`. SQLite's `lower()` folds
  only ASCII letters (Postgres folds all of Unicode), so "Ä" and "ä" are
  different names for now.

**Foreign keys and deletes.**

- `readings`, `copies`, `shelf_books` and `book_tags` reference `user_books` by
  `(user_id, work_id)` with `ON DELETE CASCADE`. Deleting the library entry
  removes them, and none can exist for a book that isn't in the library.
  Code that adds a reading, copy, shelf entry or tag creates the `user_books` row
  first. This is why `shelf_books` has a `user_id` column.
- `shelf_books (shelf_id, user_id)` references `shelves (id, user_id)`, and
  `book_tags (tag_id, user_id)` references `tags (id, user_id)`, both
  cascading. Deleting a shelf or tag removes only its links, and a link
  can't point at another user's shelf or tag.
- Deleting a user cascades to their sessions, library, shelves and tags.
- `user_books` and `copies` reference `books` by `(book_id, work_id)`, so
  the edition always belongs to the work, and shared `books` rows can't be
  deleted while anyone has them. These two keys are
  `DEFERRABLE INITIALLY DEFERRED`: they are checked at commit, so one
  transaction can move an edition to another work with everything that uses
  it.

**Indexes.** These serve the library list (by `added_at`, filtered by
status, shelf or tag), ISBN lookup (the unique `isbn13`) and every foreign
key's child columns.

**Migrations.** Files are `NNNN_name.sql`, embedded and applied in order at
startup. Each one is recorded in `schema_migrations`. All the ones a
database lacks run in one transaction, so an upgrade happens completely or
not at all, and after a failed one the old version still opens the
database. A binary refuses to start on a database that has a migration it
doesn't know.

**Migrations are append-only, from v1 (T9) on.** Never edit or delete
a merged migration; add a new numbered file. The runner can't tell
that an applied migration changed, so an edit would leave existing
databases with a different schema than new ones. `TestShippedMigrations`
(`internal/db/migrate_test.go`) pins every file's SHA-256 (with line
endings normalized to LF). Editing a file fails it, and a new file must
be added to its list.

Foreign keys stay on while migrations run, and SQLite ignores `PRAGMA
foreign_keys` inside a transaction. So a migration that rebuilds a table
(create the new table, copy the rows, drop the old one, rename) must never
drop a table while another one references it with `ON DELETE CASCADE`.
`0003_works.sql` shows how: it rebuilds the referencing tables too, and
drops those first. `upgrade_test.go` upgrades databases made by released
versions (`internal/db/testdata`) and compares every value.

Migrations are a small in-house runner rather than a library such as goose:
we only need forward SQL files, and it keeps the dependency list to the
SQLite driver and `x/crypto`.

**Connections.** WAL journaling, `foreign_keys` on, a 5 s busy timeout, and
a pool of 8 connections. SQLite keeps its temporary data in memory, so the
server needs no writable directory besides the database's own. Transactions begin `IMMEDIATE`, so writers queue
for the lock instead of failing when a read turns into a write. Keep
read-only queries outside transactions. Editing a library entry or a copy
relies on this: it reads the row, changes the set fields and writes them all
back, so an edit made in between would be lost. A PostgreSQL port needs
`SELECT … FOR UPDATE` for those reads.

## Book metadata

The code is `internal/books`.

- **ISBNs** may be typed as ISBN-10 or ISBN-13, with spaces or hyphens.
  Both check digits are verified, and an ISBN-13 must start with 978 or
  979. They are stored as ISBN-13.
- **Lookup by ISBN** goes: local `books` table, then Open Library's Read API,
  `/api/volumes/brief/isbn/<13>.json`. It also finds older editions filed
  under only the ISBN-10, and answers `[]` for an ISBN it doesn't know. The
  result is stored permanently with source `openlibrary`. Two lookups racing
  on the same new ISBN store it once (`ON CONFLICT (isbn13) DO NOTHING`).
- **One request gets everything.** `/api/books` is faster (0.4 s against 2.6 s
  on average, 23 new books each), but a book needs two of those requests: one
  form has the work id, the other the work's authors. The second request took
  other people's turns, and a co-author missed then is missed for good, because
  stored books are never updated.
- **Authors** are those of the edition, then any others Open Library gives for
  the work. Either list can lack someone. In a sample of 109 books, the
  edition's missed a co-author of *American Prometheus*, and the work's missed
  Jane Austen on three editions of *Pride and Prejudice*. The cost is an
  illustrator or narrator too many.
- **If no author is found,** the web UI stores nothing yet: a stored book can't
  be edited, and everyone on the server shares it. It opens the add-book form
  with all that Open Library knows filled in (`LookupWithAuthor`), so that a
  person can add the author or confirm that there is none. The API has no
  form, so its lookup stores the book without an author.
- **Open Library data is trimmed to fit** rather than rejected. The year
  is the first four-digit number in `publish_date`. A title has its
  subtitle appended. Over-long text is shortened, and an out-of-range year
  or page count is dropped.
- **Covers** are linked, not downloaded: `cover_url` is the medium image
  Open Library reports (`covers.openlibrary.org/b/id/…`), and empty when it
  has none. A stored cover URL must have exactly that form, so manual entry
  can't add arbitrary image links. The add-book form has hidden fields for the
  cover and the work id, and drops both if the ISBN was changed, because it is
  another book then. The API doesn't accept a cover.
- **Requests** send `User-Agent: BiblioBud
  (+https://github.com/bibliobud/bibliobud; self-hosted book tracker)`, which
  names the project and not the person running it unless they opt in (see
  below). It carries no version: Open Library doesn't ask for one, and it
  would tell a third party which release each server runs. A request may
  take 12 s: some lookups take 10 s, and so does an overloaded Open Library to
  answer a search with a 503. The response
  cap is 1 MiB. A transport error, a timeout, rate limiting or a non-404 error
  status means Open Library is unavailable (`ErrUnavailable`), and the user can
  still enter the book by hand. Rate limiting and a 503 are `ErrBusy`, a kind
  of `ErrUnavailable` with its own message: trying again in a minute helps.

- **Manual entry** requires only a title. The limits are:
  - title 500 characters;
  - at most 50 authors of 200 characters each;
  - publisher 200 characters;
  - year 1 to next year;
  - pages 1 to 100000.

  An ISBN that is already stored is refused (books are never overwritten);
  the web form then opens the stored book.
- **Search** shows one list: stored books, then others from
  [the local copy](#the-local-copy-of-open-library). It doesn't say which is which,
  because that makes no difference to someone looking for a book (maintainer,
  2026-12-27). Every word must appear, ignoring
  ASCII case, in the title or an author's name; a query that is a valid
  ISBN matches that ISBN. The page has one result per work, with its number of
  editions. It shows the edition the user's library shows, or else the oldest
  that matches; an ISBN always shows its own edition. A stored book leads to its
  page, any other to its editions. The API's `source=local` has only stored books,
  and lists every edition.
- **Searching Open Library** (`/search.json`, asking for each work's best-matching
  edition) happens by itself only if nothing here matches. Otherwise a button does
  it. What it finds comes right after the stored books, in its own order. Each
  result comes with one edition's ISBN, and choosing an edition runs the ISBN lookup,
  which stores it. An ISBN that isn't stored goes straight to that lookup: one
  request instead of two. The query ends with
  `isbn:*`: otherwise the best-matching edition often has no ISBN, and 1 to 6
  of 20 results were lost. A query with quotes or brackets, or ending
  in an operator such as `NOT`, goes without it, because it would then mean
  something else. So does one with `OR`, which Open Library answers with a
  503 when `isbn:*` follows. The request must ask for the field `key`, or
  every result comes without its edition. An ISBN that Open Library
  has under two works is listed once, so a search can still return a few
  results fewer than `limit`. Works without any ISBN are left out; add those by
  hand.
- **Other editions** of a result come from Open Library's
  `/works/<id>/editions.json`, 50 at a time and only when someone asks for
  them, because *Pride and Prejudice* has 4000. The list has no author names,
  so the page's address carries those of the search result. The book page links to
  it too, for someone with another edition than the stored one. An edition
  without an ISBN can't be looked up; it opens the filled-in add-book form.

### The local copy of Open Library

Every work and edition that a search or a list of editions returns is kept for
good, whether or not anyone adds it (maintainer, 2026-12-27). Over time that
makes a copy of the part of Open Library that people here look for. Its monthly
export has far more than anyone needs. The code is `internal/books/kept.go`.

- **It is not `books`.** A search result is incomplete, and a stored book is never
  corrected. `books` also feeds the owner's duplicates and the likely matches,
  which would fill with books nobody has.
- **It has nothing about people:** not who searched, for what or when.
- **It only grows from what people ask.** Nothing is fetched ahead or in the
  background: Open Library asks clients not to download in bulk through its API.
- **There is no limit.** It is part of every backup. Someone with an account could
  fill the disk on purpose, at one request a second.
- **A newer answer replaces an older one,** but a search never replaces what a list
  said, which is the edition's full record.
- **A list of editions** is kept in pages, as it was asked for, and only for a work
  that a search found. After a year it is asked for again, so that new editions
  appear; if that fails, the old one is used.
- **An edition of two works,** such as an omnibus, is kept once for each, and
  always looked up, because it isn't clear whose authors it has.

**A lookup is skipped if the copy has all that it would find.** That needs one
edition with the ISBN, from a list less than a year old, with a title, and a name
for each of its authors. A list has only author ids. A search has names with ids, for the work's
authors. On 2026-12-27, 117 of 132 looked-up books passed, all with exactly the
authors that the lookup gave. An edition known only from a search doesn't pass,
because a search has no page count.

**A repeated search** isn't asked again for 7 days, also if it found nothing. The
last 200 searches are in memory (`searchcache.go`), so a restart forgets them, but
not the books they found. The same search at the same time is asked once.

**Searching the copy** also finds a work by the title of any of its editions, such
as a translation. It reads every row, because an
ordinary index can't find words inside a title. With 100,000 editions that took 0.2
to 0.6 s on a laptop (2026-12-27); that many takes about 2000 opened lists. If it
ever gets slow, use the database's full-text search, which isn't portable SQL.

### Open Library etiquette

Open Library's guidelines (openlibrary.org/developers/api, read
2026-12-09 and 2026-12-27):
- Requests for a person, in the moment, are welcome. Don't make hundreds of
  requests for single books.
- Anonymous clients get 1 request/s. Clients whose User-Agent carries a
  contact email or phone number get 3 requests/s.
- Cache responses. See [the local copy](#the-local-copy-of-open-library).
- Never bulk-download (use the data dumps), scrape, or spread requests
  across IPs.

429 and `Retry-After` aren't documented, so we handle them defensively.
Every request goes through `openLibrary.get`:

- **Rate limit.** Requests are spaced at least 1 s apart (a token bucket
  with a burst of one).
  - Setting `BIBLIOBUD_OPENLIBRARY_CONTACT` adds `; contact: <email>` to the
    User-Agent, and the spacing becomes ⅓ s. It's opt-in, because it names
    whoever runs the server.
  - A request waits at most 2 s for its turn. Past that it fails at once as
    busy.
  - The limiter, negative cache and metrics belong to a `books.Service`.
    `main` builds one per process and hands it to both the web UI and the
    API, so they share one budget.
- **Backoff.**
  - A 429 stops all requests for its `Retry-After`: seconds or an
    HTTP-date, 60 s if missing or zero, capped at 10 min.
  - A 503 with `Retry-After` does the same, and without one stops nothing.
  - Nothing is retried automatically.
- **Automatic searches pause.** After any request fails, a search that finds nothing
  here doesn't ask by itself for a minute, or for as long as Open Library asked. The
  button shows instead, and the page says why.
- **No wasted answers.** Someone who leaves while waiting for their turn gives it
  back. Once the request is sent, it finishes, and the answer is kept.
- **Negative cache.** An ISBN Open Library doesn't know is answered "not
  found" without asking again for 1 h. At most 1000 are kept, oldest
  dropped first. Stored books never reach Open Library at all.
- **Covers** are hotlinked and load in users' browsers, so the server
  limiter doesn't apply to them. Open Library limits only cover URLs by
  ISBN, OCLC or LCCN (100 per IP per 5 min). We only link by cover ID
  (`/b/id/…`), which isn't limited.
- **Metrics** are counted in memory and only logged: there's no admin role
  to serve them to. The server logs a summary every 15 min when there was
  traffic, and at shutdown. It has totals since start:
  - requests by `<endpoint>.<outcome>`, where the endpoint is `books`,
    `search`, `auto_search` (nobody pressed the button) or `editions`, and the outcome is `ok`, `not_found`, `unavailable`,
    `busy`, `cached_not_found` or `kept` (these two asked nothing);
  - average and maximum upstream latency by endpoint;
  - the longest wait in the limiter.

  There are no histograms: OpenTelemetry has its own, if it is added
  ([#53](https://github.com/bibliobud/bibliobud/issues/53)).

## Library

The code is `internal/library`. It owns `user_books`, `readings`, `copies`,
`shelves`, `shelf_books`, `tags` and `book_tags`, and only reads `books`.

- **Editions and works.** Methods take the id of any edition (`bookID`) and
  find its work (`workID`) themselves, so callers only need edition ids.
- **Regrouping.** `regroup` (`regroup.go`) is the only code that changes an
  edition's work. It moves some editions of a work to another one; joining
  two works moves all of them and deletes the emptied work. In the same
  transaction, for each person who has the work:
  - Copies follow their edition. Status, rating, notes, readings, shelves and
    tags follow the edition the entry shows. If that leaves copies on the
    other side, they get a plain entry there.
  - If they already have an entry for the other work, the two become one
    (`joinEntries`). The entry whose status is further along stays (read,
    did not finish, reading, want to read, none; on a tie, the one of the
    work moved to). Its blanks are filled from the other. Copies, shelves,
    tags, both notes and the earlier `added_at` are kept. Values that differ
    become a line in the notes: `Joined on 2026-12-27 from Weyward (ISBN
    9781250288974): rating 3.5.` The notes can pass the
    10 000 characters a person can type; they are still accepted unchanged
    with a new rating or date, but an edit has to fit the limit.
  - Every reading is kept (`moveReadings`). Two become one only if they are the
    same time: they share a start or a finish date, and the other date is the
    same or missing in one of them.
  - Moving an edition back out doesn't undo such a join: the joined details
    stay with the edition the entry shows.
- **Who may regroup.** The server's owner. Anyone else can only move an
  edition that is alone in its work and in nobody else's library, so that
  adding a second edition doesn't need the owner. `MoveEdition` checks this
  inside its transaction. `CanLink` asks the same thing beforehand, for
  whether to show "Same book".
- **The owner confirms first.** `PreviewJoin` and `PreviewSeparate` count the
  people a change affects, for a page that says so. That page's form sends back
  every edition it showed, and `JoinWorks` and `SeparateEdition` refuse with
  `ErrChanged` if there are others by then. A join is also refused if more
  people have both books than the page said, because their entries would become
  one, which can't be undone. The API doesn't ask for any of this.
- **Possible duplicates.** `Duplicates` lists every two works that look alike, by
  the rule under "Matches". It leaves none out, because a book without an author
  can look like several different ones and only the owner can tell which is
  real. It reads every book once and compares only those with the same title or
  Open Library work. Pairs that are different books stay on the list: there is
  no "ignore" yet.
- **Works are named by an edition.** `MoveEdition` and `JoinWorks` take book
  ids and find the works inside their transaction. A work id from outside
  could be out of date and belong to another book by now (see "Editions and
  works" under the API).
- **Matches.** `library.Matches` suggests works for a person to choose from,
  and nothing is grouped by itself. An edition matches when Open Library has
  both under one work, or when the titles are equal without case,
  punctuation, a subtitle after `:` or anything in brackets, and they share an
  author or one of them has none. The works the user owns come first, then
  the rest of their library, then the others, and only then is the list cut to
  5: the one that stops you buying a book twice must not be cut.
- **Anchoring.** Every write that adds something to a book (status,
  rating, notes, a reading, a copy, a shelf entry or a tag) first creates
  the `user_books` row if it's missing, in the same `IMMEDIATE`
  transaction, with `INSERT … ON CONFLICT DO NOTHING`. It checks that the
  book exists first and fails with "book not found" otherwise, so a
  mistyped id never anchors anything. Deleting the last copy leaves the
  entry; the book is just no longer owned.
- **Validation** (in Go): `rating` is above 0, up to 5; dates are real `YYYY-MM-DD` dates;
  notes (entry and copy) at most 10 000 characters. `finished_on` may be
  before `started_on` (imported data does that).
- **Readings** (`readings.go`) are listed newest first: by finish date, or start
  date if there is none, then those without dates; the one added last wins a
  tie. An `Entry` carries the newest one's dates, so that the library list
  needs no second query.
- **Read again** (`ReadAgain`) is the only action that changes both the status
  and the readings. It is offered when the status is `read` or `dnf`: the status
  becomes `reading`, and a reading that starts today is added. If the book was
  `read` or `dnf` without any readings, one without dates comes first, for the
  earlier time. Pressing it twice does nothing more, and an unfinished reading
  from today is used again. On a page that is out of date it works from any
  status but `reading`. "Today" is the server's date, which can be a day off for
  the reader.
- **Copies.** `format` is `hardcover`, `paperback`, `ebook`, `audiobook`,
  `other` or `""` (not set). `condition` is `new`, `like_new`,
  `very_good`, `good`, `fair`, `poor` or `""`. E-books and audiobooks
  count: you own a book when you have any copy of it.
- **Listing.** The library is listed newest first, by
  `(added_at, work_id)` descending; `work_id` breaks ties. Paging is by
  keyset, not offset, so adding or removing books between pages never
  skips or repeats one. The cursor is base64url of
  `<added_at RFC 3339 UTC>|<work_id>`; clients treat it as opaque. The next
  page is `WHERE (added_at, work_id) < (cursor)`, a row-value comparison
  that SQLite and PostgreSQL both support. It is not signed: a forged
  cursor can only page through the caller's own rows. Page size is 1–200,
  default 50. The status filter takes a status or `none` (no status).
  The shelf and tag filters take one id each, and all filters combine
  (AND) as `EXISTS` subqueries on `shelf_books` and `book_tags`. A shelf
  or tag id that isn't the user's is "not found", not an empty list. The
  cursor doesn't record the filters; send the same ones with it.
- **Shelves and tags** are per-user named collections. The code calls
  either one a `Collection`, and a `CollectionKind` (`Shelf` or `Tag`)
  says which. One set of methods in `shelves_tags.go` serves both, and
  their arguments go user, shelf or tag, book. A `CollectionID` holds a
  kind and an id, so swapping a shelf or tag id with a book id doesn't
  compile.
  - Names are trimmed, 1–100 characters, with no control characters
    (so no line breaks). They are unique per user ignoring case. Create
    is `INSERT … ON CONFLICT DO NOTHING RETURNING id`, so a taken name
    returns no row; rename checks for another row with
    `lower(name) = lower($1)` inside the `IMMEDIATE` transaction, so
    renaming "sci-fi" to "Sci-Fi" works.
  - Shelves sort by `position` (0–1 000 000, default 0), then name
    ignoring case; tags sort by name. Only the API sets a position; the
    web UI has no reordering, so shelves are alphabetical unless an API
    client moves them.
  - Shelving or tagging a book anchors its entry (see above). Doing it
    twice changes nothing. Taking a book off a shelf or untagging it is
    not an error when it wasn't there, and leaves the entry.
  - Deleting a shelf or tag removes only its links; the books stay in
    the library. Lists show each shelf's and tag's book count.
  - Adding by name (the book page's "new shelf" box) uses the existing
    shelf or tag of that name, ignoring case, or creates it, in the same
    transaction as the anchor and the link.

## Auth

The code is `internal/auth`.

- Local accounts only: username or email plus a bcrypt-hashed password.
  Email is optional; nothing sends mail.
- **Usernames** are 3 to 32 ASCII letters, digits, `_`, `-` or `.`. ASCII
  only, because SQLite's `lower()` folds only ASCII. No `@`, so a login
  string containing `@` is looked up as an email and anything else as a
  username, and one user's username can never be another's email.
- **Emails** are optional, trimmed, and must parse as a bare address
  (`net/mail`), at most 254 bytes. Blank is stored as `NULL`.
- **Passwords** are at least 8 characters and at most 72 bytes (bcrypt's
  limit; longer ones are rejected, never truncated), hashed with bcrypt
  cost 12. An unknown login still runs a bcrypt compare against a dummy
  hash, and both failures give the same error. Changing the password ends
  every other session of that user.
- **Signups:** the first account can always sign up. After that,
  `--signup` / `BIBLIOBUD_SIGNUP` (`open` or `closed`, default `closed`) controls
  signups. The "any users yet?" check and the insert run in one
  transaction; ours begin `IMMEDIATE`, so concurrent signups queue on the
  write lock and only one can be first. A PostgreSQL port needs a table
  lock there. There is no signup route in the API: the first account is
  made in the browser.
- **The owner** is the one user who may do what affects the whole server:
  for now, add users. `User.IsOwner` is the check. It is read from the
  database on every request, so a change applies to open sessions too.
  - The first account to sign up becomes the owner, in the transaction that
    creates it. The migration that added the role gave it to the oldest
    account (the lowest id).
  - Nothing in the web UI, the API or an import can set it. Moving it to
    another account is SQL on the database file
    ([self-hosting.md](self-hosting.md#users)): whoever can write that file
    controls the server anyway. One owner needs no screens to grant and
    remove the role, and no rule for the last owner.
- **Adding users:** the owner can add users whether signups are open or
  closed, on `/users` or with `POST /api/v1/users`. The same rules apply as
  at signup. The owner types the first password and passes it on, so no page
  or response ever holds a password. The new user isn't made to change it,
  only advised to: the owner knows it until then, but usually controls the
  database already.
- **Sessions:** a random 32-byte token, hex-encoded (64 characters). Only
  its SHA-256 hash is stored. A session lasts 4 hours by default
  (`--session-lifetime` changes it) and slides: when it is used with
  less than half its lifetime left, it is extended to a full lifetime
  again (and the cookie re-sent). So an idle session ends after one
  lifetime, an active one stays signed in, and renewal costs at most one
  write per session per half-lifetime. Logout deletes the row.
  Expired rows are deleted whenever a session is created (sessions are
  only created at login and signup, so the table stays bounded without a
  background job), and lookups check the expiry too.
- The browser gets the token as the `bibliobud_session` cookie: `HttpOnly`,
  `SameSite=Lax`, `Path=/`. It is also marked `Secure` when the request came
  in over HTTPS, directly or through a proxy, so plain-HTTP LAN installs
  still work. API clients send it as `Authorization: Bearer <token>`. One
  middleware accepts either (the bearer header wins if present) and puts
  the user in the request context; it never rejects. The API answers
  `401 unauthorized` itself, and web pages redirect to `/login?next=…`.
- **A session that ends while a form is open.** An HTMX edit gets a `401`
  and the page stays as it is, so nothing typed is lost; `feedback.js` says
  to log in from another tab. A plain form redirects to
  `/login?next=<the form's page>&expired=1`, where the login page explains.
  Its text is lost: keeping it would mean storing submitted forms on the
  server. The return page comes from the posted path (`formPage`), not from
  `Referer`, because after a rejected form the browser's address is the
  posted path, which can't be opened. Login only ever returns to a path on
  this site (`safeNext`).
- **The client** (address and scheme) is resolved once per request by
  `internal/realip`, honouring forwarded headers only from trusted
  proxies (see "Reverse proxies"). The cookie's `Secure` flag, the
  plain-HTTP notice and the per-client login limit all use it.
- **Plain-HTTP notice:** the login and signup pages warn that the
  password crosses the network unencrypted when the client's request is
  not HTTPS and the client address is not loopback. Behind a trusted
  proxy both are the client's, so a remote client of a plain-HTTP proxy
  is warned. An untrusted proxy on the same host looks like loopback, so
  it gets no notice; the startup warning (see "Transport security")
  covers that case.
- `http.CrossOriginProtection` wraps every state-changing route,
  including login and logout.
- **Login rate limiting** (`internal/auth/ratelimit.go`, in-memory token
  buckets, checked before bcrypt so it also caps CPU; a token is
  reserved before the password check and given back if it doesn't
  count, so concurrent guesses can't all pass on the last one):
  - Per client address (the resolved client IP; IPv6 grouped by /64): 20
    attempts at once, then one every 6 s. Every attempt counts.
  - Per login name (trimmed, lower-cased, so spellings share one): 20
    wrong passwords, then one every 30 s, about 2,880 guesses a day
    against one account from any number of addresses. Only failures
    count. Unknown logins get buckets too, so a 429 doesn't reveal which
    accounts exist.
  - Per user for the current password in a password change: same as per
    login.
  - Past a limit the request is refused without checking the password:
    the API answers `429 too_many_attempts` with `Retry-After`; the web
    pages answer `429` with "Too many attempts. Try again in N seconds"
    (or minutes).
  - Trade-off: an attacker can keep an owner from logging in by password
    while the attack lasts (one try every 30 s); existing sessions keep
    working. Accepted for a self-hosted app.
  - Behind a reverse proxy, the per-client key is the client's address
    only if the proxy is in `--trusted-proxies`. Otherwise every client
    shares the proxy's bucket: one attacker trying a login every 6 s
    locks out password login for everyone, and the site takes about 10
    logins a minute. The per-login limit holds either way. Trusting a
    proxy that doesn't set `X-Forwarded-For` itself (or a network that
    holds untrusted hosts) lets clients pick their own key and evade the
    per-client limit.
  - Login names are hashed (SHA-256) for their keys, so a long login
    costs no more memory than a short one.
  - Each table holds at most 10,000 keys; refilled buckets are swept.
    When full, a new key replaces the one with the most tokens left and
    takes over its tokens, but always gets at least one. Taking them over
    means an attacker can't win back guesses at a login by pushing it out
    with other names; the minimum of one means filling the table can't
    lock anyone out. Trade-offs: while a table is full, a new key may get
    fewer than 20 attempts before it has to wait; and if every bucket is
    empty, which takes about 333 wrong passwords a second for logins, a
    login that is pushed out can come back with one extra guess.
  - State is per process and lost on restart. Signup is not limited:
    it is open only for the first account or with `BIBLIOBUD_SIGNUP=open`,
    and bcrypt's cost is its brake.

## Web UI

Pages: library (filter by status, shelf or tag), book detail, scan, add
book, search, shelves, tags, import, settings, add a user, login and signup.

How pages look, behave and are worded is in [style-guide.md](style-guide.md).
Read it before changing one.

Navigation is one block in `templates/layout.html` ("site-nav"), laid out by
`static/app.css` without scripts. From 60rem wide it is a row at the top with
a search field. Narrower, Library, Scan and Search are a bar fixed to the
bottom, and the rest is in Menu, a `<details>`. On screens lower than 30rem
nothing is fixed. While the bar is fixed, `<html class="signed-in">` makes the
page keep room for it, so it never covers what has the focus.

Book pages:

- `/scan` scans a barcode or takes a typed ISBN. `/scan?isbn=…` looks the
  book up (and stores it), then redirects to the book's page. If neither
  this server nor Open Library knows the ISBN, or Open Library is down, it
  offers the add-book form prefilled with the ISBN. The redirect adds
  `?from=scan`, for "Scan another"; search results link with `&from=search`,
  which leaves it out.
- `/books/new` (form) and `POST /books` add a book by hand. The query can fill
  in every field. With `source=openlibrary` the page starts with the cover and
  the answer box, because someone who scans a book in a shop needs to know
  whether they own it, not a form. "Same book" follows on the book's page.
- `/books/{id}` is the book detail page: the book's facts, and the
  library controls (see the library pages below). After the add-book
  form, `?notice=added` or `?notice=exists` shows a banner; so does
  `?notice=saved`, `copy-deleted` or `reading-deleted` after an edit without HTMX, and `bought`,
  `shown`, `linked`, `joined` or `separated` after the buttons for editions. The page is about one edition,
  and the entry and copies are those of its work. A box under the title
  answers "do I have this?", followed by the likely matches
  ([style guide](style-guide.md#the-answer); `newAnswer` in
  `internal/web/editions.go`).
- `/search?q=` searches local books, with a "Search Open Library" button
  (`&source=openlibrary`). Each Open Library result is a book and
  links to its editions. If it has only one, or the search was for its ISBN,
  it links to `/scan?isbn=…&author=…&from=search` instead. The authors are for
  the add-book form, in case the lookup finds none.
- `/search/editions/{work}` lists the editions of a work on Open Library
  (`&offset=` for the next 50). Choosing one is that same `/scan` link. The
  book page then says if you may own another
  edition, and nothing is grouped by itself.

Scanning uses the browser's `BarcodeDetector` API with the camera
(`static/scan.js`, EAN-13 codes starting 978 or 979). Browsers without
it, such as Safari and Firefox, fall back to typing the ISBN. So do pages
served over plain HTTP from anywhere but localhost, because browsers only
give the camera to secure contexts; put HTTPS in front to scan from a
phone. The page says why the camera isn't offered. A small JS barcode
library can be added later if that proves too limiting.

HTMX handles in-place edits: status changes, shelf and tag toggles, and
adding copies. Every page also works as a normal full-page load.

Library pages (all need a signed-in user; `GET /` redirects to
`/library`):

```
GET  /library?status=&shelf=&tag=&cursor=     the library, newest first; empty shelf/tag = any
GET  /books/{id}                              book detail; entry and copies if in the library
POST /books/{id}/library                      add to library
POST /books/{id}/library/delete               remove from library
POST /books/{id}/bought                       "I bought it": a copy of this edition, unless there is one
POST /books/{id}/edition                      show this edition in the library
GET  /books/{id}/match?q=                     "Link another edition": find a book here that this is an edition of
POST /books/{id}/work                         "Same book": link to the work of the book `same_as`
GET  /books/{id}/join?same_as=                owner: who joining the two books affects
POST /books/{id}/join                         owner: join them (`edition`: each edition shown, `both`: people with both)
GET  /books/{id}/separate                     owner: who separating this edition affects
POST /books/{id}/separate                     owner: give it a work of its own (`edition` as above)
POST /books/{id}/entry                        set the posted fields of status, rating, notes
POST /books/{id}/read-again                   status reading, and a reading that starts today
POST /books/{id}/readings                     add a reading, unless one has the same dates
POST /books/{id}/readings/{reading_id}        set both dates of a reading
POST /books/{id}/readings/{reading_id}/delete delete a reading
POST /books/{id}/copies                       add a copy
POST /books/{id}/copies/{copy_id}             edit a copy (the form posts every field)
POST /books/{id}/copies/{copy_id}/delete      delete a copy
POST /books/{id}/shelves                      put on the shelf named `name` (created if new)
POST /books/{id}/shelves/{shelf_id}           on=1 puts it on the shelf, on=0 takes it off
POST /books/{id}/tags                         tag with the tag named `name` (created if new)
POST /books/{id}/tags/{tag_id}                on=1 tags, on=0 untags

GET  /shelves                                 shelves with book counts; create, rename, delete
POST /shelves                                 create (`name`)
POST /shelves/{id}                            rename (`name`)
POST /shelves/{id}/delete                     delete; its books stay in the library
GET  /tags, POST /tags, POST /tags/{id},
POST /tags/{id}/delete                        the same for tags

GET  /duplicates                              owner: books that may be here twice
```

The toggles post the wanted state rather than "flip", so a double
submit can't undo itself. Each shelf and tag on its page links to the
library filtered by it, and the library page has a shelf and tag filter
form when the user has any.

**Deleting takes two steps** and needs no JavaScript. Each delete button is in a
closed `<details class="fold">` that says what is lost. Only deleting a copy or
a reading uses HTMX, because it stays on the page. The others are plain forms that redirect to
`/library?notice=removed`, or to the shelves or tags page with `?notice=deleted`.

"Same book" links at once only while that changes nobody else's library.
Otherwise the owner gets the join page, and others don't get the button. If a
link is refused, the page doesn't say why, because the reason can be that
somebody else has the book. "Same book" on a book with several editions joins
all of them; to move only one, separate it first. The code is
`internal/web/owner.go`.

Other pages that show a book (scan, add, search) link to `/books/{id}` and
use the `POST /books/{id}/library` form to add it. A plain form POST
redirects back to the book page (303). An HTMX POST gets the changed
section (`entry`, `shelves-tags` or `copies`, with the answer box if it can
have changed), or 422 with the section
showing its errors; the `htmx-config` meta tag tells HTMX to swap 422
responses. An unknown or non-canonical id is the 404 page.

**What an edit replaces.** Each form on the book page takes only its own
part out of that section (`hx-target` and `hx-select` name the same id), so
unsaved edits in the other forms stay. Counts and toggles that hold no typed
text are updated with `hx-select-oob`. So is the answer box, by everything
that can change it. Adding or deleting a copy also updates `#editions`, because
the likely matches, and "Link another edition" with them, depend on whether you
own the book. Saving a copy also updates its delete fold, which names the copy.
Adding a copy also sends the new copy by itself, for the end of the list.
The list of readings is the exception: every change to one swaps all of it,
because a new date can change the order. Dates typed in a second reading at the
same time are lost. Buttons have ids, so HTMX puts the focus
back on the one that was pressed. If that button is gone, `feedback.js`
moves the focus to the section's heading.

**Saying how an edit ended.** `static/feedback.js`, on every page, listens
for HTMX's events and writes the result beside the button (the form's `.form-status`): "Saved"
until the form is edited again, "Saving…" when it takes over half a second,
or what went wrong (server error, no answer, signed out, gone). A form
without that element gets one, so no HTMX action can fail silently. The
layout has two hidden live regions that repeat the message for screen
readers. If someone types or presses another button of the form while it is
saving, the form isn't replaced: HTMX then still sends the second press, and
later text stays, with a message that it isn't saved. After adding a copy,
reading, shelf or tag, that message says where to edit it, not "Save again", which
would add another. No answer from the server doesn't prove that nothing was
saved, so that message only says it may not have been. A failed request never
changes the form.

Templates live in `internal/web/templates`: `layout.html` (the document
shell, plus shared blocks), optional `partials/*.html`, and one file per
page in `pages/`, each defining `title` and `content`. All are parsed
once at startup, so a broken template stops the server from starting.
A handler calls `render(w, r, status, "page", data)`: a normal request
gets the full document, and an HTMX request (`HX-Request`, but not
boosted or a history restore) gets just the page's `<title>` and
`content`. `renderBlock` renders one named block for smaller swaps.
Pages render into a buffer first, so a template error gives a clean 500
page. Unknown paths outside `/api/v1` get the HTML 404 page, and a known
path with the wrong method gets the HTML 405 page with an `Allow` header.
Both come from the catch-all `/` handler, which asks the `ServeMux`
whether the path matches a route under another method
(`internal/routing`); no method-less patterns are registered, so a literal
path beside a wildcard (`/books/new`, `/books/{id}`) is fine. The API does
the same under `/api/v1/`.

Pages are sent with `Cache-Control: no-store`: they carry per-user data
and have no validators, and this keeps signed-in pages out of the disk and
back/forward caches after logout.

Account pages are `/login`, `/signup`, `/settings` (change password,
and links to import and export), `/import` (see "Import"), `/users` (the
form to add a user; owner only, others get a 403 page and no link to it) and
`POST /logout`; the nav shows who is signed in and a log-out button.
Forms are plain HTML forms that work without JS. HTMX's history cache is
off (`historyCacheSize: 0` in a `htmx-config` meta tag), because it
keeps pages in `localStorage`, which outlives logout; history restores
fetch the page from the server instead.

**Content-Security-Policy.** Every response (pages, static files, API,
errors) carries:

```
default-src 'none'; script-src 'self'; style-src 'self';
img-src 'self' https://covers.openlibrary.org https://archive.org https://*.archive.org;
connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'
```

- There is no inline script, `style=` attribute or `hx-on` anywhere. The
  only scripts are `htmx.min.js`, `feedback.js` and `scan.js` in `/static/`.
- Covers need the archive.org hosts: `covers.openlibrary.org` redirects
  to `archive.org` and then to an `iaNNN.us.archive.org` host, and CSP
  checks every hop.
- The camera stream is a `srcObject`, not a URL, so it needs no
  `media-src`.
- `frame-ancestors 'none'` blocks framing (clickjacking).
- The `htmx-config` meta tag sets three keys so htmx fits the policy:
  - `includeIndicatorStyles: false`: htmx would inject a `<style>` element
    for `.htmx-indicator`, which we don't use.
  - `allowEval: false`: htmx would use `Function()` for `hx-on` and
    trigger filters, which we don't use.
  - `allowScriptTags: false`: swapped-in HTML never runs scripts.
- A page that needs another source adds it here and in
  `cmd/bibliobud/middleware.go` in the same change.

**Panics.** `recoverPanics` in `cmd/bibliobud` recovers handler panics. It
logs the value and stack at error level and answers 500: the JSON
`internal_error` under `/api/v1/`, the HTML error page (or fragment for
HTMX) elsewhere. Headers the handler had set are dropped; those of the
outer middleware (HSTS, CSP) stay. If the response had already started
(a write or a flush), it re-panics with `http.ErrAbortHandler`, which
cuts the connection instead of ending a truncated response as if it
were complete. `http.ErrAbortHandler` itself passes through.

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

POST   /users                        add a user (owner only)

GET    /books/isbn/{isbn}            look up (cache, then Open Library)
GET    /books/search?q=&source=&limit=
POST   /books                        manual entry
GET    /books/matches/{book_id}      works that look like the same book
PUT    /books/{book_id}/work         move the edition to another book's work, or a new one
POST   /books/{book_id}/join         move its whole work into another book's work (owner only)

GET    /library?status=&shelf=&tag=&cursor=&limit=
GET    /library/{book_id}            entry with editions, copies, shelves, tags
PUT    /library/{book_id}            add if missing; replace status, rating, notes; newest reading's dates
DELETE /library/{book_id}            hard delete, with copies, shelf entries, tags
PUT    /library/{book_id}/edition    show this edition in your library

POST   /library/{book_id}/readings   add a time you read it (adds the book if missing)
PUT    /readings/{id}                set both dates
DELETE /readings/{id}

POST   /library/{book_id}/copies     add a copy (adds the book if missing)
PATCH  /copies/{id}                  change the fields present
DELETE /copies/{id}

GET    /shelves                      POST /shelves
PATCH  /shelves/{id}                 DELETE /shelves/{id}
PUT    /shelves/{id}/books/{book_id} DELETE /shelves/{id}/books/{book_id}

GET    /tags                         POST /tags
PATCH  /tags/{id}                    DELETE /tags/{id}
PUT    /library/{book_id}/tags/{tag_id}
DELETE /library/{book_id}/tags/{tag_id}

POST   /import/{source}              multipart CSV (goodreads, hardcover); counts and row errors
GET    /export                       full JSON export
```

- Every route except `POST /session` needs a signed-in user and answers
  `401` with code `unauthorized` (and `WWW-Authenticate: Bearer`)
  without one.
- `POST /session` takes `{"login": "<username or email>", "password":
  "..."}` and returns `201 {"token", "expires_at", "user"}`, `422
  invalid_field` when `login` or `password` is missing, `401
  invalid_credentials`, or `429 too_many_attempts` with `Retry-After`
  (seconds) once a limit is hit (see "Auth"). It sets no cookie. `DELETE /session` ends the
  session the request used and returns `204`. `GET /me` returns `{"id",
  "username", "email", "is_owner", "created_at"}`, with `email` null when
  unset.
- `POST /users` takes `{"username", "email", "password"}` (`email` is
  optional) and returns `201` with the new user in the `/me` shape. It
  doesn't log anyone in. Errors: `403 owner_only` for anyone but the
  server's owner, the body errors below, `422 invalid_field`, `409
  user_exists` (the username or email is taken, ignoring case).
- **Books.** A book is `{"id", "work_id", "isbn13", "title", "authors", "publisher",
  "published_year", "page_count", "cover_url", "source", "openlibrary_work",
  "created_at"}`. `isbn13`, `published_year`, `page_count` and
  `openlibrary_work` (such as `"OL45804W"`) are null when unknown.
  - `GET /books/isbn/{isbn}` takes either ISBN form and returns `200`
    with the book. Errors: `400 invalid_isbn`, `404 not_found` (unknown to
    Open Library too), `502 upstream_unavailable`, `503 upstream_busy` (try
    again in a minute).
  - `GET /books/search` has `source` `local` (the default) or
    `openlibrary`, and `limit` 1–50 (default 20). Results come as one page,
    so `next_cursor` is null. Open Library results have `null` for `id`,
    `work_id` and `created_at` and are not stored; look one up by `isbn13` to
    store it. Errors: `400` `missing_query`, `invalid_source` or
    `invalid_limit`; `502 upstream_unavailable`; `503 upstream_busy`.
  - `POST /books` takes `{"isbn", "title", "authors", "publisher",
    "published_year", "page_count"}` (only `title` is required) and
    returns `201` with the book. Errors: the body errors below, `422
    invalid_field`, `409 book_exists` (the message gives the stored id).
- **Editions and works.** `{book_id}` in a library route can be any edition
  of the work, so `book.id` in the answer can differ from it. `work_id`
  is only for comparing: books with the same one, in the same answer, are
  editions of one work. It is never sent back. Requests name a work by any
  of its editions, because a join deletes the emptied work and its id can go
  to the next new book, while a book's id always means the same edition.
  - A work is `{"work_id", "editions"}`, where `editions` is every book in
    it.
  - `GET /books/matches/{book_id}` lists at most 5 works, as one page, the
    ones you own first.
    Errors: `404 book_not_found`.
  - `PUT /books/{book_id}/work` takes `{"same_as": 12}`, the id of a book in
    the work to move to, or `null` for a new work. It returns `200` with the
    work the book is now in. Errors: `403 owner_only`, `404 book_not_found`,
    `422 invalid_field`.
  - `POST /books/{book_id}/join` takes `{"into": 12}`, also a book's id. It
    moves every edition of the first book's work to the second's, and
    returns `200` with that work. If both are in one work already, nothing
    changes, so repeating it is harmless. Errors: `403 owner_only`, `404
    book_not_found`, `422 invalid_field`.
  - `PUT /library/{book_id}/edition` has no body and returns `200` with the
    entry. Errors: `404 not_in_library`.
- Errors look like `{"error": {"code": "not_found", "message": "..."}}`.
  The status code carries the HTTP meaning, and `code` is a short,
  stable snake_case string.
- Lists return `{"items": [...], "next_cursor": "..."}`, where the cursor
  is opaque. `items` is always an array, and `next_cursor` is `null` on
  the last page.
- Every JSON request body is decoded the same way. Bodies are at most
  64 KiB (`413 request_too_large` otherwise); an empty body counts as
  `{}`. Unknown fields, trailing data
  and malformed JSON get `400 invalid_json`. A value that breaks a rule
  gets `422 invalid_field`, with the field named in the message.
- **Library shapes.** An entry is `{"book": {...}, "status", "rating",
  "started_on", "finished_on", "notes", "added_at",
  "owned", "copy_count"}`, where `book` has the shape above; unknown or
  unset values are `null`. `GET
  /library/{book_id}` adds `"editions"` (every book of the work),
  `"readings"` (`{"id", "started_on", "finished_on"}`, newest first),
  `"copies"`, `"shelves"` and `"tags"` (arrays; shelves and tags are
  `{"id", "name"}`). A copy is `{"id", "book_id",
  "format", "condition", "signed", "acquired_on", "notes"}`. `rating` is a
  number, such as `4` or `4.5`.
- `PUT /library/{book_id}` is a full replace of status, rating and notes:
  an omitted or `null` field is cleared (`""` status or dates and `0`
  rating are rejected; send `null`). The dates are different, because an entry
  had only two before it had readings. With at least one date, both are set on
  the newest reading, or on a new one if there is none. Without, readings stay
  as they are, so that a client that only sets a rating can't lose any. It
  answers `201` when it added the book, else `200`, with the entry. `PATCH /copies/{id}` changes only the fields present;
  `"acquired_on": null` clears the date, and `book_id` can change to another
  edition of the same work. Copy routes reject
  `"acquired_on": ""`.
- **Readings.** `started_on` and `finished_on` of an entry are those of its
  newest reading. `POST /library/{book_id}/readings` takes `{"started_on",
  "finished_on"}`, both optional, adds the book if needed, and answers `201`
  with the reading. If one with the same dates is there already, that is the
  answer, so sending it twice is safe. `PUT /readings/{id}` sets both dates and answers `200`;
  `DELETE /readings/{id}` answers `204`. None of them changes the status.
- `GET /library` takes `status` (`wanted`, `reading`, `read`, `dnf` or
  `none`), `shelf` and `tag` (ids), `cursor` and `limit` (1–200, default
  50); the filters combine. Bad values get `400` `invalid_status`,
  `invalid_shelf`, `invalid_tag`, `invalid_cursor` or `invalid_limit`; a
  shelf or tag that isn't yours gets `404 shelf_not_found` or
  `tag_not_found`.
- **Shelves and tags.** A shelf is `{"id", "name", "position",
  "book_count"}`, a tag `{"id", "name", "book_count"}`. `GET /shelves`
  and `GET /tags` return every one as a single page. `POST` takes
  `{"name"}` (shelves also `"position"`) and answers `201`; `PATCH`
  changes the fields present (`name`, and `position` for shelves; `null`
  is rejected) and answers `200`. A name you already have, ignoring
  case, is `409 shelf_exists` or `tag_exists`. `DELETE /shelves/{id}`
  and `/tags/{id}` answer `204`.
- `PUT /shelves/{id}/books/{book_id}` and `PUT
  /library/{book_id}/tags/{tag_id}` add the book to the library if
  needed, then link it; both are idempotent and answer `204`. The
  matching `DELETE`s answer `204` even if the link wasn't there.
- Library errors: `404 book_not_found` (no such book), `404
  not_in_library` (the book isn't in your library), `404
  reading_not_found`, `404
  copy_not_found`, `404 shelf_not_found` and `404 tag_not_found` (none
  of yours with that id; other users' look the same).
- Breaking changes go under `/api/v2`. Until a third-party client exists,
  documentation is the route list above plus request and response
  examples in handler tests.

- **Import.** `POST /import/{source}` (`goodreads` or `hardcover`) takes
  `multipart/form-data` with the CSV in a `file` field, at most 16 MiB in
  all, and answers `200 {"source", "created", "updated", "skipped",
  "failed", "error_count", "errors": [{"row", "message"}],
  "replaced_ratings": [{"book", "old", "new"}],
  "likely_matches": [{"book", "same_as"}]}` (see "Import"). Errors: `404 unknown_source`, `400 invalid_upload` (not
  multipart, or no `file` field), `408 request_timeout` (the upload took
  over 5 minutes; see "Timeouts"), `413 request_too_large`, `422
  invalid_csv` (not CSV, a required column missing, or over 50 000 rows;
  the message says which).
- **Export.** `GET /export` answers `200` with `Content-Disposition:
  attachment; filename="bibliobud-export-YYYY-MM-DD.json"` and
  `{"format": "bibliobud", "version": 2, "exported_at", "user", "shelves",
  "tags", "library"}`: `user` is the `/me` shape, shelves and tags the
  shapes above, and `library` every entry in the `GET /library/{book_id}`
  shape (with editions, readings, copies, shelves and tags), oldest first. The
  entry's own two dates repeat its newest reading. The client
  has 5 minutes to receive it (see "Timeouts"). Version 1 (up to v0.2.0) had
  no `work_id`, `editions` or `readings`, every copy was of the entry's `book`,
  and ratings were whole numbers.
  `work_id` only groups books within one file.

## Import

The code is `internal/importer`, with one parser package per source
(`importer/goodreads`, `importer/hardcover`). A parser turns its CSV into
`importer.Record`s; one shared step applies them. The sources are
registered in `cmd/bibliobud` (`newServices`).

- **Synchronous, no network.** Book facts (title, authors, ISBN,
  publisher, pages, year) come from the CSV, so an import makes no Open
  Library calls. The whole file is parsed before anything is written.
- **CSV.** Columns are found by header name; order and extra columns
  don't matter, and a UTF-8 byte order mark is ignored. Required columns
  missing, malformed CSV, or more than 50 000 rows fail the whole file.
  Row numbers are spreadsheet rows (the header is row 1), which can differ
  from line numbers when a review spans lines.
- **Short rows.** A row with fewer fields than the header fails and stores
  nothing; the other rows are imported. The usual cause is a file cut off
  part-way, where the row's last value may be only half there. A cut can't
  be detected between two rows, in the last column, or in the header after
  the required columns, because the exports have no row count or end marker.
  With the services' own column order, such a cut leaves things out but
  doesn't store a wrong book. Excel can also shorten rows when it saves a
  CSV whose last column is empty, as Hardcover's often is; import the
  original export instead.
- **Books.** Matched by ISBN-13, then ISBN-10, else stored as a new book
  with `source` set to the import's (`goodreads`, `hardcover`). Data is
  trimmed to fit like Open Library data, not rejected. An invalid ISBN is
  ignored (and reported). A row without an ISBN matches a stored book
  without one whose title and authors are exactly the same, so
  re-importing doesn't duplicate it; otherwise it stores a new one. A row
  without a title fails if its book isn't stored yet.
- **Entries.** Each row is applied in one transaction (entry, fields,
  shelves, tags, copy). This is the rule for the edition an entry shows; see
  the next point for others. Only values present in the file are written: an
  empty field never clears anything, shelves and tags are only added, and
  notes, when present, replace the entry's notes, unless they are already in
  there as whole paragraphs (joined works have more after them). A new entry's
  `added_at` is the source's date added (at 12:00 UTC); an existing
  entry keeps its own. Owned rows add one copy (format from the binding)
  only if the user has no copy of that edition yet.
- **Several editions of one work.** An import never groups editions, but they
  may be grouped already. Only a row for the edition the entry shows is
  applied as above, and only the first such row in a file (a new entry
  shows the edition of its first row). Every other row for the work,
  including a repeated one, only fills blanks and adds its copy, shelves,
  tags and notes (after the ones there, unless they are there already). A
  value that differs is left out and reported for its row. So importing a
  file again after two works were joined doesn't undo the join.
- **Readings.** The dates of a row are a reading, whatever the edition
  (`importReading`). An import never deletes a reading or changes a date that is
  there:
  1. The same time is there already, by the rule under "Regrouping": only its
     blanks are filled.
  2. A reading shares one date but differs in the other: it stays, and the
     file's date is reported for the row. Someone may have corrected it.
  3. There is a reading without dates: it gets these.
  4. There are as many readings as the row's read count (Goodreads): someone
     corrected one, so the file's date is reported for the row. This is only for
     the row that is applied in full, because the count is of one edition.
  5. Otherwise it is a new reading. So a book on several rows was read several
     times.

  A read count above 1 (Goodreads) then adds readings without dates until there
  are that many, at most 100. A reading that was deleted by hand comes back
  with the next import, as shelves and tags do. So does one that had every date
  changed that the file has, if rule 4 doesn't apply or there is a reading
  without dates to fill.
- **Likely matches.** The result lists up to 20 pairs of books in the user's
  library that may be editions of one work, where at least one was added by
  this import and the user may link them. It is found in one pass over the
  library, so a long file doesn't mean a search for every row.
- **Idempotent.** Importing the same file again creates nothing new and
  reports every row as updated.
- **Stopped part-way.** Rows are committed one at a time, so an import cut
  short (by a database error or the client leaving) keeps the rows already
  applied. An upload that times out or is too large applies none, since the
  whole file is read first. After a database error the web page shows the
  counts so far with the error and says that importing the file again is
  safe. The API answers with the error alone (its error shape has no
  counts); the client re-imports the file.
- **Counts.** `created` (new entries), `updated` (entries already there),
  `skipped` (rows the source marks as not to import), `failed` (rows that
  couldn't be imported). `errors` lists up to 1000 problems by row;
  `error_count` counts them all. A problem with one field (a bad date, an
  unknown status) drops that field and still imports the row.
- **Notes** are the private notes, then the review text after a blank
  line, cut to 10 000 characters. Reviews aren't a separate feature in
  v1, but the text isn't thrown away.
- **Ratings** are kept as written. The result lists every
  rating that the file's replaced, apart from the problems, because the user
  may have set it by hand. Up to v0.2.0, imports
  rounded halves up; importing the same file again corrects those ratings,
  for entries that show the row's edition.
- Shelf and tag names are cut to 100 characters, with control characters
  turned into spaces.

Goodreads (documented export header; no real sample yet):

| Column | Becomes |
|---|---|
| `ISBN13`, `ISBN` | ISBNs, unwrapped from `="..."` |
| `Author`, `Additional Authors` (comma-separated) | authors |
| `Year Published`, else `Original Publication Year` | year |
| `Exclusive Shelf` | `to-read` → `wanted`, `currently-reading` → `reading`, `read` → `read`; any other exclusive shelf → no status and a shelf |
| `Bookshelves` (comma-separated) | shelves, except those three |
| `My Rating` | rating; 0 means unrated |
| `Date Read` (`YYYY/MM/DD`) | a reading's finish date; only the last one is exported |
| `Read Count` | readings without dates, up to that many in all |
| `Date Added` (`YYYY/MM/DD`) | `added_at` |
| `Private Notes`, `My Review` | notes (`<br/>` becomes a line break) |
| `Owned Copies > 0`, `Binding` | one copy, format from the binding |

Hardcover (from a real export; only `Read` and single values seen):

| Column | Becomes |
|---|---|
| `ISBN 13`, `ISBN 10` | ISBNs (written plainly) |
| `Author` | authors, split on `,` or `;` (unconfirmed separator) |
| `Publish Date` | year |
| `Status` | Want to Read → `wanted`, Currently Reading → `reading`, Read → `read`, Did Not Finish → `dnf`, Paused → `reading` plus the shelf "Paused", Ignored → row skipped; matched ignoring case, spaces, `_` and `-`; unknown → no status, reported |
| `Rating` (decimal, halves) | rating; 0 means unrated |
| `Date Started`, `Date Finished` (ISO) | a reading; how a book read twice is exported is unknown |
| `Date Added` (ISO) | `added_at` |
| `Lists`, `Tags` | shelves, tags; split on `,` or `;` (unconfirmed) |
| `Private Notes`, `Review` | notes |
| `Owned` (`true`), `Binding` else `Media` | one copy, format from the binding |

Ignored: series, privacy, Hardcover ids, ASIN, genres, moods, content
warnings and review metadata.

The web page `/import` has one file field and a submit button per source,
each posting to its own `/import/{source}` (`formaction`), like the API.
The source is in the URL so that it is known before the streamed file.
`GET /import/{source}` shows the form too, for going back to a result page.
The settings page links to it and to `/api/v1/export`; the API accepts the
browser's session cookie, so the export downloads directly.

## Configuration

The code is `cmd/bibliobud/config.go`.

- **Every setting is both a flag and an environment variable.** The
  variable's name is mechanical: `BIBLIOBUD_` plus the flag name in upper
  case with `-` as `_` (`--session-lifetime` ↔
  `BIBLIOBUD_SESSION_LIFETIME`). Flags suit `go run` and systemd units;
  variables suit containers.
- **Precedence:** flag, then variable, then default. An empty variable
  counts as unset. Variable names match as `os.Getenv` matches them
  (ignoring case on Windows; the first of duplicates wins).
- **Validation** happens at startup, before the database is opened. Every
  bad value is reported at once, each naming its source (`--signup` or
  `BIBLIOBUD_SIGNUP`), and the process exits with status 2.
- A `BIBLIOBUD_*` variable that names no setting (a likely typo) is
  logged as a warning, not an error, so dropping a setting later doesn't
  break existing deployments.
- `--help` lists every setting with its variable and default.
  `--version` prints the version, VCS revision and time, and Go version,
  and exits. The version comes from `-ldflags "-X main.version=…"` when
  set (release and Docker builds), otherwise from the module build info:
  a tag or pseudo-version with `go build`/`go install`, `(devel)` with
  `go run`. `--help` and `--version` have no variable. The version is
  also logged at startup.

| Flag                    | Variable                        | Default               | Meaning |
|-------------------------|---------------------------------|-----------------------|---------|
| `--addr`                | `BIBLIOBUD_ADDR`                | `:8080`               | Listen address, `host:port`; an empty host means every interface |
| `--db`                  | `BIBLIOBUD_DB`                  | `./data/bibliobud.db` | SQLite file; its directory is created if missing |
| `--signup`              | `BIBLIOBUD_SIGNUP`              | `closed`              | `open` (anyone can sign up) or `closed` (only the owner adds users); the first account can always sign up (see "Auth") |
| `--session-lifetime`    | `BIBLIOBUD_SESSION_LIFETIME`    | `4h`                  | How long a login lasts without use (a Go duration such as `30m`, `4h` or `720h`; at least `1m`) |
| `--openlibrary-contact` | `BIBLIOBUD_OPENLIBRARY_CONTACT` | unset                 | Bare email address for Open Library's User-Agent (see "Open Library etiquette") |
| `--tls-cert`            | `BIBLIOBUD_TLS_CERT`            | unset                 | PEM certificate (with intermediates) for serving HTTPS directly; needs `--tls-key` |
| `--tls-key`             | `BIBLIOBUD_TLS_KEY`             | unset                 | PEM private key for `--tls-cert` |
| `--trusted-proxies`     | `BIBLIOBUD_TRUSTED_PROXIES`     | `127.0.0.0/8,::1`     | Reverse proxies whose forwarded headers are believed: comma-separated IPs and CIDRs, or `none` (see "Reverse proxies") |

Flags are written Unix-style, `--name value` or `--name=value`, in docs,
help output and messages. Go's `flag` package also accepts a single
dash, so `-name` works too, and its own errors (an unknown flag, a value
that doesn't parse) name the flag that way.

The container image sets `BIBLIOBUD_DB=/data/bibliobud.db` and
`BIBLIOBUD_ADDR=:8080` (see "Container image").

Room for later settings, none implemented yet:
- **OpenTelemetry (T10):** the SDK's standard `OTEL_*` variables
  (`OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_SERVICE_NAME`, …) are honoured as
  they are, not mirrored as `BIBLIOBUD_*` settings, so existing collector
  docs apply. Any BiblioBud-specific switch follows the scheme above.

### Transport security

Passwords and session tokens must not cross a network in plain text,
but plain-HTTP LAN installs keep working. Two ways to get HTTPS:

- **A TLS reverse proxy** (Caddy, nginx, …) in front. It owns
  certificates, redirects and HSTS; BiblioBud listens on loopback.
- **Built-in TLS:** set `--tls-cert` and `--tls-key` (standard library
  only; TLS 1.2 minimum). The pair is loaded at startup, before the
  database is opened, so a bad file fails fast; replacing it needs a
  restart. There is no HTTP-to-HTTPS redirect listener. Failed TLS
  handshakes (scanners, plain-HTTP clients) are logged at debug level,
  not error.

Over built-in TLS, every response carries
`Strict-Transport-Security: max-age=31536000`: no `includeSubDomains`
(the domain may host other services) and no `preload`. Browsers ignore
it over plain HTTP and on certificate errors, so a self-signed LAN
certificate does no harm. Behind a proxy the header is the proxy's job.

Warnings when neither applies:
- At startup, a `WARN` log when TLS is off and `--addr` is not
  loopback-only (an empty host, `0.0.0.0` or a LAN address).
- On the login and signup pages, the plain-HTTP notice (see "Auth").

### Reverse proxies

The code is `internal/realip`; one middleware, outermost in
`withMiddleware` (`cmd/bibliobud/middleware.go`), resolves each request's
client once.

- `--trusted-proxies` lists the proxies whose `X-Forwarded-For` and
  `X-Forwarded-Proto` are believed: comma-separated IPs and CIDRs
  (`10.0.0.0/8, 192.0.2.7, fd00::/8`), validated at startup. Host bits
  in a CIDR are ignored. Addresses are matched unmapped, so IPv4
  proxies need IPv4 entries (`::/0` matches no IPv4 peer). `none`
  trusts nobody; since an empty variable
  counts as unset, `BIBLIOBUD_TRUSTED_PROXIES=none` is how to turn it
  off from the environment.
- **Default: loopback** (`127.0.0.0/8,::1`), so a proxy on the same host
  needs no setting. The cost: whatever arrives from loopback can forge
  its client address (choosing its own per-client bucket) or mark its
  own cookie `Secure`. That is a local process, but also every remote
  client of a same-host proxy that passes headers through instead of
  setting them (nginx without the lines below), or of a forwarder that
  makes remote clients look local (SSH tunnels, Tor onion services,
  some rootless-container port forwarding). Such setups should use
  `none` or fix the proxy. The per-login limit holds regardless.
  Accepted for the zero-config same-host case.
- Trust only the proxies themselves: a client inside a trusted range
  is skipped by the walk below, so it can forge its address.
- **Client address:** if the direct peer is trusted, `X-Forwarded-For`
  (all its lines, in order) is walked right to left, skipping trusted
  addresses; the first untrusted one is the client. Proxies append, so
  anything left of it may be forged. Entries may carry a port or IPv6
  brackets. An unparseable or empty entry stops the walk at the trusted
  hop that sent it; if every entry is trusted, the leftmost is the
  client. From an untrusted peer, the peer is the client and the headers
  are ignored.
- **HTTPS:** a TLS connection, or, from a trusted peer, a first
  `X-Forwarded-Proto` value of `https` (case-insensitive).
- RFC 7239 `Forwarded` is not read: Caddy and nginx send `X-Forwarded-*`.
- Behind a TLS proxy, make sure it sets both headers: Caddy does by
  default; nginx needs `proxy_set_header X-Forwarded-For
  $proxy_add_x_forwarded_for;` and `proxy_set_header X-Forwarded-Proto
  $scheme;`. A proxy on another host (another container, a load
  balancer) must be listed, or its clients share one login bucket and
  their cookies lose `Secure`.
- Before this setting, `X-Forwarded-Proto` was believed from any peer.
  No release shipped with that, so nothing breaks; a remote proxy that
  isn't listed now gets non-`Secure` cookies and, if not loopback, the
  plain-HTTP notice on its HTTPS pages.
- Request logs don't record client addresses.

Automatic certificates (Let's Encrypt via
`golang.org/x/crypto/acme/autocert`, with a `:80` listener for
challenges and redirects) are deferred past v1. Caddy in front does
this already, and built-in TLS covers installs without a proxy. Adding
it would mean a second listener, a certificate cache in `/data`, and
port 80 inside containers.

## Backups

`bibliobud backup <file>` writes a copy of the database to a new file, and
`bibliobud backup -` to standard output, for a container without a shell. The
code is `internal/db/backup.go` (copy and check) and `cmd/bibliobud/backup.go`
(files, exit codes). The steps for people are in
[self-hosting.md](self-hosting.md#backups).

- **Any time.** `VACUUM INTO` reads in one transaction, so the copy is the
  database at one moment, and WAL lets others keep writing. The result is one
  file without a `-wal`. SQLite's backup API could do the same, but needs the
  driver's own types.
- **Never changes the database.** The connection is read-only and runs no
  migrations, so a new version can back up an old database before upgrading it.
- **Checked before it counts.** The copy must pass `integrity_check` and
  `foreign_key_check` and have a schema version. A damaged database therefore
  fails its backup, instead of quietly replacing good ones.
- **Never half a file.** The copy is a temporary file, readable only by its
  owner, in the directory of the new file. It is flushed to disk and then
  renamed. An existing file is never replaced. For standard output it is next to
  the database, because a container may have no other writable place.
- **Exit codes:** 0 done, 1 failed, 2 wrong command line or setting. The file
  comes right after `backup`, and any settings after it are read as for the
  server. Only `--db` matters, but a bad value in another one also stops it.
- **Restoring is done by hand,** with the server stopped: a command couldn't
  reliably tell that a server still uses the files (maintainer, 2026-12-27).

## Container image

`Dockerfile`, with `.dockerignore` keeping everything but the Go sources
out of the build context. User docs are in `docs/self-hosting.md`.

- **Build stage:** the same `golang:<ver>-alpine` image and digest as the
  CI container (a CI step compares them). It runs with `GOTOOLCHAIN=local`
  and `CGO_ENABLED=0` (modernc SQLite needs no cgo), using `-trimpath
  -ldflags "-s -w -X main.version=$VERSION"`; the `VERSION` build arg
  defaults to `dev`. It builds on the host platform and cross-compiles
  for the target, so multi-platform builds need no emulation.
- **Final stage:** `gcr.io/distroless/static-debian13:nonroot`, pinned
  by digest. It has CA certificates (for Open Library), tzdata and user
  65532, and no shell. Scratch would need all three copied in by hand.
  The image runs as 65532:65532. `/data` is a volume, created owned by
  65532 so a new named volume is writable; a bind mount must be chowned
  on the host.
- Defaults: `BIBLIOBUD_DB=/data/bibliobud.db`, `BIBLIOBUD_ADDR=:8080`,
  `EXPOSE 8080`. No `HEALTHCHECK`: there's no shell, curl or health
  endpoint.
- **Published** to `ghcr.io/bibliobud/bibliobud` by
  `.github/workflows/release.yml`, for `linux/amd64` and `linux/arm64`, on
  every release after `v0.1.0`. Each platform's image is built and
  smoke-tested on its own kind of runner. The files that passed are the ones
  pushed; nothing is rebuilt. A maintainer approves the push. `latest` is the
  newest stable version. [releasing.md](releasing.md) has the steps, the
  locks and who can do what.
- `test/container` smoke-tests a built image (see [Testing](#testing)).

### Timeouts

A client must not hold a connection open by sending slowly. The
server settings are in `cmd/bibliobud` (`newServer`). The body and
transfer deadlines are in `internal/deadline`: one middleware plus two
helpers, set with `http.ResponseController`.

| Limit | Value | Applies to |
|---|---|---|
| `ReadHeaderTimeout` | 10 s | request line and headers |
| `MaxHeaderBytes` | 64 KiB | headers; over it, `431` |
| `IdleTimeout` | 120 s | a kept-alive connection between requests |
| Body deadline | 30 s | every request body, from when the handler chain starts. Forms and JSON are at most 64 KiB, which takes about 9 s at 56 kbit/s. |
| Upload deadline | 5 min | an import's body, from when the handler has checked the caller. 16 MiB takes 5 min at about 450 kbit/s. |
| Download deadline | 5 min | writing the export |

- **No server-wide `ReadTimeout` or `WriteTimeout`.**
  - One value can't suit both a login and an import.
  - `WriteTimeout` also counts the time the handler works, so it would cut off a long import.
  - With the middleware, unauthenticated routes (`POST /login`, `POST /api/v1/session`) get only the 30 s window. Imports extend their deadline only after authentication.
- **Handlers are not limited.** net/http clears the read deadline once the body has been read. It clears the write deadline after each response. So a deadline bounds only the client's transfer, not the handler's work, and doesn't carry over to the next request on the connection.
- **On expiry:**
  - the API answers `408 request_timeout`;
  - the web import page answers `408` with the form and a message;
  - other web forms answer `400` ("could not be read");
  - net/http then closes the connection.
- **Not configurable.** The values are generous constants. A TLS reverse proxy usually buffers request bodies, so these limits matter most when BiblioBud is exposed directly. If one needs tuning, it becomes a setting under the scheme above.

## Testing

`go test ./...`. Tests use a real SQLite database in `t.TempDir()`,
`httptest` for handlers, and an `httptest.Server` that stands in for Open
Library. No mocks of our own packages. `dbtest.Open(t)` (in
`internal/db/dbtest`) returns a migrated database for a test.
`internal/auth/authtest` makes signed-in requests:
`authtest.NewService(t, db)` is an auth service with signups open and the
cheapest bcrypt cost, `authtest.Login(t, db)` creates a fresh user and
session and returns `(auth.User, token)`, and `authtest.Authorize(req,
token)` or `authtest.AddCookie(req, token)` attaches the token as an API
client or a browser would. `internal/books/bookstest` is the fake Open
Library: `bookstest.NewService(t, db)` returns a books service backed by
an `httptest.Server`. Its `AddEdition`, `SetSearch`, `SetWorkEditions` and `FailWith` set
what it answers, and it counts requests. The api and web test helpers
use it, so no test reaches the real network. Import tests use synthetic
exports in `internal/importer/*/testdata`, with the real header and
invented rows; never commit a real export.

`test/container` tests a built image from the outside, through the `docker`
CLI and HTTP. It checks the image's user and volume, signs up, adds a book,
imports the Goodreads fixture twice (the second time must change nothing),
then stops the container and starts a new one on the same volume. The
session and password must still work and the export must be identical. It
then backs up the running server, restores the copy on a new volume with the
command from `self-hosting.md`, and compares the export again. It
also checks that the process runs as non-root, stops with status 0 and logs
no errors, panics or 5xx answers. `go test ./...` skips it unless `SMOKE_IMAGE` names
an image; the package comment lists its other settings.

CI (`.github/workflows/ci.yml`, check `CI / test`) runs gofmt, `go vet`,
staticcheck, `go build` and `go test -race` on every PR, merge-queue entry
and push to `main`, inside a digest-pinned `golang` Alpine image; actions are
pinned by SHA. It also checks that the image matches go.mod's toolchain
and the Dockerfile's build stage. `CI / docker` builds the image and runs
the container smoke test on the runner's Docker. Both checks are required on
`main`. `release.yml` runs `CI / test` again on a tagged commit, and the
container smoke test on each image it is about to publish.
`smoke-live.yml` runs the smoke test weekly and on demand, plus a
lookup on the real Open Library; it is separate so that an outage there can't
block a merge. All three use `.github/actions/container-smoke`, which puts a
report (commit, image ID, Docker version, each step) on the run page and
keeps it with the container logs for 90 days as an artifact.

## Milestones

1. **Skeleton:** server, config, migrations, signup/login/logout, base layout.
2. **Books:** ISBN lookup, Open Library client, scan page, manual entry.
3. **Library:** status, rating, copies, shelves, tags, filtered library view.
4. **Portability:** GoodReads and Hardcover import, and JSON export.
5. **Ship:** Dockerfile (static binary, `/data` volume), self-hosting notes.

After milestone 1, milestones 2–4 touch mostly separate packages, so they
can be built in parallel worktrees.
