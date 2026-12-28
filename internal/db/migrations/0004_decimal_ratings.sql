-- Ratings are decimals, such as 4.5, instead of whole numbers.
--
-- SQLite can't change a column's type, so a new column takes the place of
-- the old one. DOUBLE PRECISION is a 64-bit number in SQLite, PostgreSQL and
-- Go alike, so a rating comes back exactly as it was given.
ALTER TABLE user_books ADD COLUMN new_rating DOUBLE PRECISION
    CHECK (new_rating > 0 AND new_rating <= 5);
UPDATE user_books SET new_rating = rating;
ALTER TABLE user_books DROP COLUMN rating;
ALTER TABLE user_books RENAME COLUMN new_rating TO rating;
