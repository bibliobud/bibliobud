-- A database made by the v0.1.0 server and dumped with the sqlite3 command:
-- three invented users, books, copies, shelves and tags added through the API,
-- and the Goodreads test file imported (twice for one user). Used by
-- upgrade_test.go. The password hashes are of a test password.
BEGIN TRANSACTION;
CREATE TABLE schema_migrations (
	version    INTEGER   PRIMARY KEY,
	name       TEXT      NOT NULL,
	applied_at TIMESTAMP NOT NULL
);
INSERT INTO schema_migrations VALUES(1,'init','2026-12-27 01:44:16.866828+00:00');
CREATE TABLE books (
    id             INTEGER   PRIMARY KEY,
    isbn13         TEXT      UNIQUE CHECK (length(isbn13) = 13),
    title          TEXT      NOT NULL CHECK (title <> ''),
    authors        TEXT      NOT NULL DEFAULT '[]', -- JSON array of names
    publisher      TEXT      NOT NULL DEFAULT '',
    published_year INTEGER,
    page_count     INTEGER   CHECK (page_count > 0),
    cover_url      TEXT      NOT NULL DEFAULT '',
    source         TEXT      NOT NULL CHECK (source <> ''), -- allowed values are checked in Go
    created_at     TIMESTAMP NOT NULL
);
INSERT INTO books VALUES(1,'9780306406157','Two Editions','["Ann Author"]','First Press',2001,120,'','manual','2026-12-27 01:44:18.356052+00:00');
INSERT INTO books VALUES(2,'9781861972712','Two Editions','["Ann Author"]','Second Press',2010,NULL,'','manual','2026-12-27 01:44:18.357511+00:00');
INSERT INTO books VALUES(3,NULL,'No Number','[]','',NULL,NULL,'','manual','2026-12-27 01:44:18.358726+00:00');
INSERT INTO books VALUES(4,NULL,'Nobody Has This','[]','',NULL,NULL,'','manual','2026-12-27 01:44:18.359916+00:00');
INSERT INTO books VALUES(5,NULL,'Ünï "quoted" ; -- 本','["O''Brien","Zoë"]','',NULL,NULL,'','manual','2026-12-27 01:44:18.361134+00:00');
INSERT INTO books VALUES(6,'9780000000057','The Gate of Stars','["Ann Author","Bo Writer","Cy Penn"]','Invented Press',2001,320,'','goodreads','2026-12-27 01:44:18.382922+00:00');
INSERT INTO books VALUES(7,NULL,'A Book Without Numbers','["Di Quill"]','',1987,NULL,'','goodreads','2026-12-27 01:44:18.383758+00:00');
INSERT INTO books VALUES(8,'9780000000064','Rivers Under Glass','["Ed Inkwell"]','Made Up Books',2015,412,'','goodreads','2026-12-27 01:44:18.384296+00:00');
INSERT INTO books VALUES(9,'9780000000071','The Long Interval','["Fay Margin"]','',2019,NULL,'','goodreads','2026-12-27 01:44:18.384709+00:00');
INSERT INTO books VALUES(10,'9780000000019','Shared Shelf Story','["Gil Page"]','Invented Press',2010,250,'','goodreads','2026-12-27 01:44:18.385565+00:00');
INSERT INTO books VALUES(11,NULL,'Odd Rating','["Hal Serif"]','',NULL,NULL,'','goodreads','2026-12-27 01:44:18.386137+00:00');
CREATE TABLE users (
    id            INTEGER   PRIMARY KEY,
    username      TEXT      NOT NULL CHECK (username <> ''),
    email         TEXT      CHECK (email <> ''), -- optional: NULL, never ''
    password_hash TEXT      NOT NULL,
    created_at    TIMESTAMP NOT NULL
);
INSERT INTO users VALUES(1,'ada','ada@example.com','$2a$12$a9By3Q0Tzlz.4/WyGgLCduhE69r8FVFxV6oPjSJxjswwUHtejsRtO','2026-12-27 01:44:17.30177+00:00');
INSERT INTO users VALUES(2,'bob',NULL,'$2a$12$b/Nm9HKFgI1kUbAr0HEM4./rr1KjE3WWSUQvCecUG9MRoSTz0VyIa','2026-12-27 01:44:17.715722+00:00');
INSERT INTO users VALUES(3,'cyd',NULL,'$2a$12$xDTVTFUkQosaZpHRNCj2aulp/S12ywZeD9kTeIuL9GXwfW1VQ/fg6','2026-12-27 01:44:18.139578+00:00');
CREATE TABLE sessions (
    token_hash TEXT      PRIMARY KEY CHECK (length(token_hash) = 64), -- hex SHA-256
    user_id    INTEGER   NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at TIMESTAMP NOT NULL,
    expires_at TIMESTAMP NOT NULL
);
INSERT INTO sessions VALUES('fe2bc699536ce0f16381852353c7b91ea05c016745478a370b22e0805e3cdf01',1,'2026-12-27 01:44:17.302222+00:00','2026-12-27 05:44:17.302222+00:00');
INSERT INTO sessions VALUES('a12a017cb85c2924b32f9d7c41aa70ead289c92e321b7278992e8b1112f803d8',1,'2026-12-27 01:44:17.510657+00:00','2026-12-27 05:44:17.510657+00:00');
INSERT INTO sessions VALUES('214c1b501d945b8bc1092d5b41cee2576a729336a521c4f261686a1ec01bcd0a',2,'2026-12-27 01:44:17.716101+00:00','2026-12-27 05:44:17.716101+00:00');
INSERT INTO sessions VALUES('2802e8fc7c1889f37d9d637476ed955471fc0d1cd2f1bdfb3d620b71b269fcf2',2,'2026-12-27 01:44:17.931094+00:00','2026-12-27 05:44:17.931094+00:00');
INSERT INTO sessions VALUES('ca34c0d9228ad69387bb12ec14afc0b0dca8ce70e4214d67fccfcb673213e2ed',3,'2026-12-27 01:44:18.139791+00:00','2026-12-27 05:44:18.139791+00:00');
INSERT INTO sessions VALUES('447c1d17029e49702ca7a0094a18448164f99b18477925c7a607f3bd85cb32b5',3,'2026-12-27 01:44:18.3537+00:00','2026-12-27 05:44:18.3537+00:00');
CREATE TABLE user_books (
    user_id     INTEGER   NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    book_id     INTEGER   NOT NULL REFERENCES books (id) ON DELETE RESTRICT,
    status      TEXT      CHECK (status IN ('wanted', 'reading', 'read', 'dnf')),
    rating      INTEGER   CHECK (rating BETWEEN 1 AND 5),
    started_on  DATE,
    finished_on DATE,
    notes       TEXT      NOT NULL DEFAULT '',
    added_at    TIMESTAMP NOT NULL,
    PRIMARY KEY (user_id, book_id)
);
INSERT INTO user_books VALUES(1,1,'read',4,'2024-01-02','2024-02-29',unistr('line one\u000aline ''two''; ☃'),'2026-12-27 01:44:18.363025+00:00');
INSERT INTO user_books VALUES(1,2,'wanted',NULL,NULL,NULL,'the paperback','2026-12-27 01:44:18.364303+00:00');
INSERT INTO user_books VALUES(1,5,'dnf',1,NULL,NULL,'','2026-12-27 01:44:18.365416+00:00');
INSERT INTO user_books VALUES(2,2,'reading',5,'2025-05-05',NULL,'','2026-12-27 01:44:18.366575+00:00');
INSERT INTO user_books VALUES(2,3,NULL,NULL,NULL,NULL,'','2026-12-27 01:44:18.367514+00:00');
INSERT INTO user_books VALUES(1,6,'read',5,NULL,'2023-04-02',unistr('signed by the author\u000a\u000aLoved it.\u000aTwice.'),'2023-01-15 12:00:00+00:00');
INSERT INTO user_books VALUES(1,7,'wanted',NULL,NULL,NULL,'','2023-02-01 12:00:00+00:00');
INSERT INTO user_books VALUES(1,8,'reading',NULL,NULL,NULL,'','2023-03-10 12:00:00+00:00');
INSERT INTO user_books VALUES(1,9,NULL,2,NULL,NULL,'','2023-03-11 12:00:00+00:00');
INSERT INTO user_books VALUES(1,10,'read',4,NULL,'2022-12-31','','2022-11-02 12:00:00+00:00');
INSERT INTO user_books VALUES(1,11,'read',NULL,NULL,NULL,'','2023-05-05 12:00:00+00:00');
INSERT INTO user_books VALUES(2,6,'read',5,NULL,'2023-04-02',unistr('signed by the author\u000a\u000aLoved it.\u000aTwice.'),'2023-01-15 12:00:00+00:00');
INSERT INTO user_books VALUES(2,7,'wanted',NULL,NULL,NULL,'','2023-02-01 12:00:00+00:00');
INSERT INTO user_books VALUES(2,8,'reading',NULL,NULL,NULL,'','2023-03-10 12:00:00+00:00');
INSERT INTO user_books VALUES(2,9,NULL,2,NULL,NULL,'','2023-03-11 12:00:00+00:00');
INSERT INTO user_books VALUES(2,10,'read',4,NULL,'2022-12-31','','2022-11-02 12:00:00+00:00');
INSERT INTO user_books VALUES(2,11,'read',NULL,NULL,NULL,'','2023-05-05 12:00:00+00:00');
CREATE TABLE copies (
    id          INTEGER PRIMARY KEY,
    user_id     INTEGER NOT NULL,
    book_id     INTEGER NOT NULL,
    format      TEXT    NOT NULL DEFAULT '',
    condition   TEXT    NOT NULL DEFAULT '',
    signed      BOOLEAN NOT NULL DEFAULT FALSE,
    acquired_on DATE,
    notes       TEXT    NOT NULL DEFAULT '',
    FOREIGN KEY (user_id, book_id) REFERENCES user_books (user_id, book_id) ON DELETE CASCADE
);
INSERT INTO copies VALUES(1,1,1,'hardcover','good',1,'2020-05-01','gift');
INSERT INTO copies VALUES(3,1,1,'ebook','',0,NULL,'');
INSERT INTO copies VALUES(4,2,2,'paperback','poor',0,NULL,'');
INSERT INTO copies VALUES(5,1,6,'paperback','',0,NULL,'');
INSERT INTO copies VALUES(6,1,10,'hardcover','',0,NULL,'');
INSERT INTO copies VALUES(7,2,6,'paperback','',0,NULL,'');
INSERT INTO copies VALUES(8,2,10,'hardcover','',0,NULL,'');
CREATE TABLE shelves (
    id       INTEGER PRIMARY KEY,
    user_id  INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name     TEXT    NOT NULL CHECK (name <> ''),
    position INTEGER NOT NULL DEFAULT 0,
    UNIQUE (id, user_id) -- target for shelf_books' (shelf_id, user_id) key
);
INSERT INTO shelves VALUES(1,1,'Favourites',7);
INSERT INTO shelves VALUES(2,1,'Empty',0);
INSERT INTO shelves VALUES(3,2,'Favourites',7);
INSERT INTO shelves VALUES(4,2,'Empty',0);
INSERT INTO shelves VALUES(5,1,'did-not-finish',0);
INSERT INTO shelves VALUES(6,1,'borrowed',0);
INSERT INTO shelves VALUES(7,2,'did-not-finish',0);
INSERT INTO shelves VALUES(8,2,'borrowed',0);
CREATE TABLE shelf_books (
    shelf_id INTEGER   NOT NULL,
    user_id  INTEGER   NOT NULL,
    book_id  INTEGER   NOT NULL,
    added_at TIMESTAMP NOT NULL,
    PRIMARY KEY (shelf_id, book_id),
    FOREIGN KEY (shelf_id, user_id) REFERENCES shelves (id, user_id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, book_id) REFERENCES user_books (user_id, book_id) ON DELETE CASCADE
);
INSERT INTO shelf_books VALUES(1,1,1,'2026-12-27 01:44:18.3755+00:00');
INSERT INTO shelf_books VALUES(1,1,2,'2026-12-27 01:44:18.377013+00:00');
INSERT INTO shelf_books VALUES(3,2,2,'2026-12-27 01:44:18.380463+00:00');
INSERT INTO shelf_books VALUES(1,1,6,'2026-12-27 01:44:18.383421+00:00');
INSERT INTO shelf_books VALUES(5,1,9,'2026-12-27 01:44:18.385101+00:00');
INSERT INTO shelf_books VALUES(6,1,9,'2026-12-27 01:44:18.385261+00:00');
INSERT INTO shelf_books VALUES(3,2,6,'2026-12-27 01:44:18.391574+00:00');
INSERT INTO shelf_books VALUES(7,2,9,'2026-12-27 01:44:18.392849+00:00');
INSERT INTO shelf_books VALUES(8,2,9,'2026-12-27 01:44:18.393013+00:00');
CREATE TABLE tags (
    id      INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name    TEXT    NOT NULL CHECK (name <> ''),
    UNIQUE (id, user_id) -- target for book_tags' (tag_id, user_id) key
);
INSERT INTO tags VALUES(1,1,'classic');
INSERT INTO tags VALUES(2,2,'classic');
CREATE TABLE book_tags (
    user_id INTEGER NOT NULL,
    book_id INTEGER NOT NULL,
    tag_id  INTEGER NOT NULL,
    PRIMARY KEY (user_id, book_id, tag_id),
    FOREIGN KEY (tag_id, user_id) REFERENCES tags (id, user_id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, book_id) REFERENCES user_books (user_id, book_id) ON DELETE CASCADE
);
INSERT INTO book_tags VALUES(1,1,1);
INSERT INTO book_tags VALUES(1,2,1);
INSERT INTO book_tags VALUES(2,2,2);
CREATE UNIQUE INDEX users_username_key ON users (lower(username));
CREATE UNIQUE INDEX users_email_key ON users (lower(email));
CREATE INDEX sessions_user_id_idx ON sessions (user_id);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);
CREATE INDEX user_books_added_idx ON user_books (user_id, added_at, book_id);
CREATE INDEX user_books_status_idx ON user_books (user_id, status, added_at, book_id);
CREATE INDEX user_books_book_id_idx ON user_books (book_id);
CREATE INDEX copies_user_book_idx ON copies (user_id, book_id);
CREATE UNIQUE INDEX shelves_user_name_key ON shelves (user_id, lower(name));
CREATE INDEX shelf_books_user_book_idx ON shelf_books (user_id, book_id);
CREATE UNIQUE INDEX tags_user_name_key ON tags (user_id, lower(name));
CREATE INDEX book_tags_tag_id_idx ON book_tags (tag_id, user_id);
COMMIT;
