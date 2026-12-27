-- The server's owner: the one user who may add others. See "Auth" in
-- docs/design.md.
ALTER TABLE users ADD COLUMN is_owner BOOLEAN NOT NULL DEFAULT FALSE;

-- On a server that already has users, the oldest account is the owner.
UPDATE users SET is_owner = TRUE WHERE id = (SELECT MIN(id) FROM users);

-- At most one owner: only the owner's row is in this index, and its
-- values must differ.
CREATE UNIQUE INDEX users_owner_key ON users (is_owner) WHERE is_owner;
