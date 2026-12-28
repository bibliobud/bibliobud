package db

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func openRaw(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := Open(t.Context(), filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func tableExists(t *testing.T, conn *sql.DB, name string) bool {
	t.Helper()
	var n int
	err := conn.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table' AND name = $1`, name).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n > 0
}

func appliedVersions(t *testing.T, conn *sql.DB) []int {
	t.Helper()
	rows, err := conn.QueryContext(t.Context(), `SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var vs []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		vs = append(vs, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return vs
}

func TestMigrateEmbedded(t *testing.T) {
	conn := openRaw(t)
	ctx := t.Context()

	v, err := Migrate(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	if v != len(shippedMigrations) {
		t.Fatalf("version = %d, want %d", v, len(shippedMigrations))
	}
	for _, table := range []string{"works", "books", "users", "sessions", "user_books", "copies",
		"shelves", "shelf_books", "tags", "book_tags", "readings", "openlibrary_works", "openlibrary_editions"} {
		if !tableExists(t, conn, table) {
			t.Errorf("table %s missing", table)
		}
	}

	// A second run, as on restart, changes nothing.
	var appliedAt string
	if err := conn.QueryRowContext(ctx, `SELECT CAST(applied_at AS TEXT) FROM schema_migrations WHERE version = 1`).Scan(&appliedAt); err != nil {
		t.Fatal(err)
	}
	v, err = Migrate(ctx, conn)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if v != len(shippedMigrations) {
		t.Fatalf("version after rerun = %d, want %d", v, len(shippedMigrations))
	}
	if got := appliedVersions(t, conn); len(got) != len(shippedMigrations) {
		t.Fatalf("applied = %v, want %d versions", got, len(shippedMigrations))
	}
	var again string
	if err := conn.QueryRowContext(ctx, `SELECT CAST(applied_at AS TEXT) FROM schema_migrations WHERE version = 1`).Scan(&again); err != nil {
		t.Fatal(err)
	}
	if again != appliedAt {
		t.Fatalf("applied_at changed from %s to %s", appliedAt, again)
	}
}

// TestMigrateOwner upgrades a database made by v0.1.0 or v0.2.0, which had
// only the first migration: the oldest user becomes the owner, and
// everything stored stays.
func TestMigrateOwner(t *testing.T) {
	old := subset(t, "0001_init.sql")

	t.Run("two users", func(t *testing.T) {
		conn := openRaw(t)
		ctx := t.Context()
		if _, err := migrate(ctx, conn, old); err != nil {
			t.Fatal(err)
		}
		// Bob has the lower id but was inserted last: ids decide, not row order.
		if _, err := conn.ExecContext(ctx, `
INSERT INTO users (id, username, password_hash, created_at) VALUES (5, 'ada', 'x', '2026-01-02 00:00:00+00:00');
INSERT INTO users (id, username, password_hash, created_at) VALUES (2, 'bob', 'y', '2026-01-01 00:00:00+00:00');
INSERT INTO books (id, title, source, created_at) VALUES (1, 'Dune', 'manual', '2026-01-02 00:00:00+00:00');
INSERT INTO user_books (user_id, book_id, notes, added_at) VALUES (5, 1, 'mine', '2026-01-02 00:00:00+00:00');
INSERT INTO sessions (token_hash, user_id, created_at, expires_at)
	SELECT 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 5, created_at, created_at FROM books`); err != nil {
			t.Fatal(err)
		}
		if _, err := Migrate(ctx, conn); err != nil {
			t.Fatal(err)
		}
		for query, want := range map[string]string{
			`SELECT group_concat(username) FROM users WHERE is_owner`:                               "bob",
			`SELECT group_concat(username || password_hash) FROM (SELECT * FROM users ORDER BY id)`: "boby,adax",
			`SELECT notes FROM user_books WHERE user_id = 5`:                                        "mine",
			`SELECT COUNT(*) FROM sessions`:                                                         "1",
		} {
			var got string
			if err := conn.QueryRowContext(ctx, query).Scan(&got); err != nil || got != want {
				t.Errorf("%s = %q, %v; want %q", query, got, err, want)
			}
		}
		// The database itself refuses a second owner.
		if _, err := conn.ExecContext(ctx, `UPDATE users SET is_owner = TRUE WHERE username = 'ada'`); err == nil {
			t.Error("a second owner was accepted")
		}
	})

	t.Run("no users", func(t *testing.T) {
		conn := openRaw(t)
		if _, err := migrate(t.Context(), conn, old); err != nil {
			t.Fatal(err)
		}
		if _, err := Migrate(t.Context(), conn); err != nil {
			t.Fatal(err)
		}
	})
}

func TestMigrateOrderAndIncremental(t *testing.T) {
	conn := openRaw(t)
	ctx := t.Context()

	fsys := fstest.MapFS{
		// 0002 depends on 0001, so file order (not map order) must hold.
		"0002_more.sql": {Data: []byte(`ALTER TABLE a ADD COLUMN b TEXT;`)},
		"0001_a.sql":    {Data: []byte(`CREATE TABLE a (id INTEGER PRIMARY KEY); CREATE TABLE z (id INTEGER);`)},
	}
	v, err := migrate(ctx, conn, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 {
		t.Fatalf("version = %d, want 2", v)
	}
	if !tableExists(t, conn, "z") {
		t.Fatal("second statement of a multi-statement migration did not run")
	}

	// A new migration is applied on the next start; old ones are not rerun.
	fsys["0010_later.sql"] = &fstest.MapFile{Data: []byte(`CREATE TABLE later (id INTEGER);`)}
	if v, err = migrate(ctx, conn, fsys); err != nil || v != 10 {
		t.Fatalf("migrate = %d, %v; want 10, nil", v, err)
	}
	if got := appliedVersions(t, conn); len(got) != 3 || got[2] != 10 {
		t.Fatalf("applied = %v, want [1 2 10]", got)
	}
}

func TestMigrateFailureRollsBack(t *testing.T) {
	conn := openRaw(t)
	ctx := t.Context()

	fsys := fstest.MapFS{
		"0001_ok.sql":  {Data: []byte(`CREATE TABLE ok (id INTEGER);`)},
		"0002_bad.sql": {Data: []byte(`CREATE TABLE half (id INTEGER); THIS IS NOT SQL;`)},
	}
	_, err := migrate(ctx, conn, fsys)
	if err == nil || !strings.Contains(err.Error(), "0002_bad") {
		t.Fatalf("err = %v, want a failure naming 0002_bad", err)
	}
	if tableExists(t, conn, "half") {
		t.Error("failed migration left table half behind")
	}
	// All or nothing: the one before it isn't kept either.
	if tableExists(t, conn, "ok") {
		t.Error("the migration before the failed one was kept")
	}
	if got := appliedVersions(t, conn); len(got) != 0 {
		t.Errorf("applied = %v, want none", got)
	}
}

func TestMigrateRefusesNewerSchema(t *testing.T) {
	conn := openRaw(t)
	ctx := t.Context()

	newer := fstest.MapFS{
		"0001_a.sql": {Data: []byte(`CREATE TABLE a (id INTEGER);`)},
		"0002_b.sql": {Data: []byte(`CREATE TABLE b (id INTEGER);`)},
	}
	if _, err := migrate(ctx, conn, newer); err != nil {
		t.Fatal(err)
	}
	older := fstest.MapFS{"0001_a.sql": newer["0001_a.sql"]}
	_, err := migrate(ctx, conn, older)
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("err = %v, want a newer-schema error", err)
	}

	// A version below the latest that this binary doesn't have, as when
	// two branches each added a migration.
	other := fstest.MapFS{
		"0001_a.sql": newer["0001_a.sql"],
		"0003_c.sql": {Data: []byte(`CREATE TABLE c (id INTEGER);`)},
	}
	_, err = migrate(ctx, conn, other)
	if err == nil || !strings.Contains(err.Error(), "migration 2") {
		t.Fatalf("err = %v, want an unknown-migration error", err)
	}
	if tableExists(t, conn, "c") {
		t.Fatal("applied 0003 on a database with an unknown migration")
	}
}

func TestLoadMigrationsRejectsBadNames(t *testing.T) {
	tests := map[string]fstest.MapFS{
		"no underscore":     {"0001.sql": {}},
		"no name":           {"0001_.sql": {}},
		"not a number":      {"abc_init.sql": {}},
		"zero":              {"0000_init.sql": {}},
		"signed":            {"+1_init.sql": {}},
		"duplicate version": {"0001_a.sql": {}, "1_b.sql": {}},
	}
	for name, fsys := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := loadMigrations(fsys); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

// shippedMigrations pins the SHA-256 of every merged migration, with line
// endings normalized to LF. Migrations are append-only (docs/design.md,
// "Migrations"): never change an entry here to make the test pass. A new
// migration gets a new entry.
var shippedMigrations = map[string]string{
	"0001_init.sql":            "83c6eadd2ded62c4678eaa3f7c693f2287462380a2c5f2b99a0542dc9453a25c",
	"0002_owner.sql":           "3211a0d1d4281ebea7db1101f30d00102ab07b0bb791a2aede1c8bb1e13582a6",
	"0003_works.sql":           "08ebabbe18c8cadc5ff5a37d0dc072854d231fb3ff8c2cddf034fc31053ea572",
	"0004_decimal_ratings.sql": "ceccc3ab3f2fff9960724410efbda5f494b4c10f715a726c3d45eae742c5635c",
	"0005_openlibrary.sql":     "28cd83b28260267856c946a3b4cfed38a3bc46fb80f2afc65de21d2372099e4f",
	"0006_readings.sql":        "9928c113bb13b4ce3255c2a1279667aeb0a224f934a304ed4af187471850c4bf",
}

func TestShippedMigrations(t *testing.T) {
	files, err := fs.Glob(migrationFS, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, path := range files {
		name := strings.TrimPrefix(path, "migrations/")
		seen[name] = true
		b, err := fs.ReadFile(migrationFS, path)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))
		got := hex.EncodeToString(sum[:])
		want, ok := shippedMigrations[name]
		switch {
		case !ok:
			t.Errorf("%s is not pinned: add %q: %q to shippedMigrations", name, name, got)
		case got != want:
			t.Errorf("%s changed (sha256 %s, pinned %s): shipped migrations are never edited; revert it and add a new migration", name, got, want)
		}
	}
	for name := range shippedMigrations {
		if !seen[name] {
			t.Errorf("%s was deleted: shipped migrations are never removed", name)
		}
	}
}

// subset returns only the named migrations.
func subset(t *testing.T, names ...string) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	for _, name := range names {
		b, err := fs.ReadFile(migrationFS, "migrations/"+name)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = &fstest.MapFile{Data: b}
	}
	return out
}
