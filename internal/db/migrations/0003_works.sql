-- Works: one library entry for all editions of a book. See "Data model" in
-- docs/design.md.
--
-- Every stored book becomes the only edition of its own work, and the work
-- gets the book's id. So each row below is copied straight across, without
-- a join that could drop or repeat rows. The ids only match here: works and
-- books added later are numbered separately.
--
-- The tables are rebuilt, because SQLite can't change a primary key or add
-- a required column with a foreign key. Foreign keys stay on: the new tables
-- are filled first, then the old ones are dropped, each after the tables
-- that refer to it, so no drop deletes anything by cascade. Renaming a table
-- also changes the foreign keys that point at it.

-- A book in the general sense, whatever the edition. Library entries belong
-- to it.
CREATE TABLE works (
    id         INTEGER   PRIMARY KEY,
    created_at TIMESTAMP NOT NULL
);
INSERT INTO works (id, created_at) SELECT id, created_at FROM books;

-- One row per edition, shared by every user, as before. New: work_id, and
-- openlibrary_work, the id Open Library files this edition under
-- ("OL27413855W"), or '' if unknown. It is only a hint for grouping: one work
-- here can hold editions from several of theirs.
CREATE TABLE new_books (
    id               INTEGER   PRIMARY KEY,
    work_id          INTEGER   NOT NULL REFERENCES works (id),
    isbn13           TEXT      UNIQUE CHECK (length(isbn13) = 13),
    title            TEXT      NOT NULL CHECK (title <> ''),
    authors          TEXT      NOT NULL DEFAULT '[]', -- JSON array of names
    publisher        TEXT      NOT NULL DEFAULT '',
    published_year   INTEGER,
    page_count       INTEGER   CHECK (page_count > 0),
    cover_url        TEXT      NOT NULL DEFAULT '',
    source           TEXT      NOT NULL CHECK (source <> ''), -- allowed values are checked in Go
    openlibrary_work TEXT      NOT NULL DEFAULT '',
    created_at       TIMESTAMP NOT NULL,
    UNIQUE (id, work_id) -- target for the (book_id, work_id) keys below
);
INSERT INTO new_books (id, work_id, isbn13, title, authors, publisher,
                       published_year, page_count, cover_url, source, created_at)
    SELECT id, id, isbn13, title, authors, publisher,
           published_year, page_count, cover_url, source, created_at FROM books;

-- The anchor: a work is in a user's library when this row exists. book_id is
-- the edition the entry shows, which need not be one the user owns.
--
-- The (book_id, work_id) keys here and in copies make sure the edition
-- belongs to the work. They are checked at commit, so that one transaction
-- can move an edition to another work together with everything that uses it.
CREATE TABLE new_user_books (
    user_id     INTEGER   NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    work_id     INTEGER   NOT NULL REFERENCES works (id),
    book_id     INTEGER   NOT NULL,
    status      TEXT      CHECK (status IN ('wanted', 'reading', 'read', 'dnf')),
    rating      INTEGER   CHECK (rating BETWEEN 1 AND 5),
    started_on  DATE,
    finished_on DATE,
    notes       TEXT      NOT NULL DEFAULT '',
    added_at    TIMESTAMP NOT NULL,
    PRIMARY KEY (user_id, work_id),
    FOREIGN KEY (book_id, work_id) REFERENCES new_books (id, work_id) DEFERRABLE INITIALLY DEFERRED
);
INSERT INTO new_user_books (user_id, work_id, book_id, status, rating,
                            started_on, finished_on, notes, added_at)
    SELECT user_id, book_id, book_id, status, rating,
           started_on, finished_on, notes, added_at FROM user_books;

-- One copy a user owns, of the edition book_id.
CREATE TABLE new_copies (
    id          INTEGER PRIMARY KEY,
    user_id     INTEGER NOT NULL,
    work_id     INTEGER NOT NULL,
    book_id     INTEGER NOT NULL,
    format      TEXT    NOT NULL DEFAULT '',
    condition   TEXT    NOT NULL DEFAULT '',
    signed      BOOLEAN NOT NULL DEFAULT FALSE,
    acquired_on DATE,
    notes       TEXT    NOT NULL DEFAULT '',
    FOREIGN KEY (user_id, work_id) REFERENCES new_user_books (user_id, work_id) ON DELETE CASCADE,
    FOREIGN KEY (book_id, work_id) REFERENCES new_books (id, work_id) DEFERRABLE INITIALLY DEFERRED
);
INSERT INTO new_copies (id, user_id, work_id, book_id, format, condition, signed, acquired_on, notes)
    SELECT id, user_id, book_id, book_id, format, condition, signed, acquired_on, notes FROM copies;

-- Shelves and tags hold works. user_id ties each row to both the shelf's or
-- tag's owner and the library entry, as before.
CREATE TABLE new_shelf_books (
    shelf_id INTEGER   NOT NULL,
    user_id  INTEGER   NOT NULL,
    work_id  INTEGER   NOT NULL,
    added_at TIMESTAMP NOT NULL,
    PRIMARY KEY (shelf_id, work_id),
    FOREIGN KEY (shelf_id, user_id) REFERENCES shelves (id, user_id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, work_id) REFERENCES new_user_books (user_id, work_id) ON DELETE CASCADE
);
INSERT INTO new_shelf_books (shelf_id, user_id, work_id, added_at)
    SELECT shelf_id, user_id, book_id, added_at FROM shelf_books;

CREATE TABLE new_book_tags (
    user_id INTEGER NOT NULL,
    work_id INTEGER NOT NULL,
    tag_id  INTEGER NOT NULL,
    PRIMARY KEY (user_id, work_id, tag_id),
    FOREIGN KEY (tag_id, user_id) REFERENCES tags (id, user_id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, work_id) REFERENCES new_user_books (user_id, work_id) ON DELETE CASCADE
);
INSERT INTO new_book_tags (user_id, work_id, tag_id)
    SELECT user_id, book_id, tag_id FROM book_tags;

DROP TABLE copies;
DROP TABLE shelf_books;
DROP TABLE book_tags;
DROP TABLE user_books;
DROP TABLE books;

ALTER TABLE new_books RENAME TO books;
ALTER TABLE new_user_books RENAME TO user_books;
ALTER TABLE new_copies RENAME TO copies;
ALTER TABLE new_shelf_books RENAME TO shelf_books;
ALTER TABLE new_book_tags RENAME TO book_tags;

-- The old indexes went with their tables.
CREATE INDEX books_work_id_idx ON books (work_id);
-- work_id is the tiebreak for paging through the library by added_at.
CREATE INDEX user_books_added_idx ON user_books (user_id, added_at, work_id);
CREATE INDEX user_books_status_idx ON user_books (user_id, status, added_at, work_id);
CREATE INDEX user_books_work_id_idx ON user_books (work_id);
CREATE INDEX user_books_book_id_idx ON user_books (book_id, work_id);
CREATE INDEX copies_user_work_idx ON copies (user_id, work_id);
CREATE INDEX copies_book_id_idx ON copies (book_id, work_id);
CREATE INDEX shelf_books_user_work_idx ON shelf_books (user_id, work_id);
CREATE INDEX book_tags_tag_id_idx ON book_tags (tag_id, user_id);
