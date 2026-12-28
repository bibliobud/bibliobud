-- Readings: every time someone reads a book, instead of one start and one
-- finish date on the entry. See "Data model" in docs/design.md.

-- One time a user read a work. Both dates can be NULL: they read it, but
-- didn't record when.
CREATE TABLE readings (
    id          INTEGER PRIMARY KEY,
    user_id     INTEGER NOT NULL,
    work_id     INTEGER NOT NULL,
    started_on  DATE,
    finished_on DATE,
    FOREIGN KEY (user_id, work_id) REFERENCES user_books (user_id, work_id) ON DELETE CASCADE
);
CREATE INDEX readings_user_work_idx ON readings (user_id, work_id);

-- The dates so far are the first reading. An entry without dates gets none,
-- whatever its status: there is nothing to keep.
INSERT INTO readings (user_id, work_id, started_on, finished_on)
    SELECT user_id, work_id, started_on, finished_on FROM user_books
    WHERE started_on IS NOT NULL OR finished_on IS NOT NULL
    ORDER BY user_id, work_id;

ALTER TABLE user_books DROP COLUMN started_on;
ALTER TABLE user_books DROP COLUMN finished_on;
