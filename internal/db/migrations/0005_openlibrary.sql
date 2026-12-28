-- What Open Library has told this server, whether or not anyone added the
-- book. See "The local copy of Open Library" in docs/design.md. Nothing here
-- refers to books: a kept result is less complete than a stored book, and
-- never changes one.

-- A work that a search returned.
CREATE TABLE openlibrary_works (
    id         TEXT    PRIMARY KEY,           -- "OL27413855W"
    title      TEXT    NOT NULL,
    authors    TEXT    NOT NULL DEFAULT '[]', -- JSON array of names
    author_ids TEXT    NOT NULL DEFAULT '[]', -- JSON array, in the order of authors
    editions   INTEGER NOT NULL               -- how many it has there
);

-- An edition of one, from a search or from the work's list of editions. An
-- edition has a row for each work whose list or search it was in.
CREATE TABLE openlibrary_editions (
    id             TEXT      NOT NULL,              -- "OL63614558M"
    work_id        TEXT      NOT NULL REFERENCES openlibrary_works (id),
    place          INTEGER,                         -- in the work's list, from 0
    from_list      BOOLEAN   NOT NULL,              -- a search gives no pages and no authors of its own
    isbn13         TEXT      CHECK (length(isbn13) = 13),
    title          TEXT      NOT NULL,
    author_ids     TEXT      NOT NULL DEFAULT '[]', -- JSON array; the names are on the work
    several_works  BOOLEAN   NOT NULL,              -- it names other works too, such as an omnibus
    publisher      TEXT      NOT NULL DEFAULT '',
    published_year INTEGER,
    page_count     INTEGER,
    format         TEXT      NOT NULL DEFAULT '',
    language       TEXT      NOT NULL DEFAULT '',   -- "eng"
    cover_url      TEXT      NOT NULL DEFAULT '',
    fetched_at     TIMESTAMP NOT NULL,
    PRIMARY KEY (id, work_id)
);
-- Not unique: Open Library can have one ISBN on several editions.
CREATE INDEX openlibrary_editions_isbn13_idx ON openlibrary_editions (isbn13);
CREATE INDEX openlibrary_editions_work_idx ON openlibrary_editions (work_id, place);
