package db

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// TestBackupWhileWriting backs up a database that is being written to. Each
// write adds a row and counts it, in one transaction, so in a copy of one
// moment the rows and the count agree.
func TestBackupWhileWriting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "live.db")
	conn, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := Migrate(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	// 5 MB, so that a copy takes much longer than a write.
	mustExec(t, conn, `CREATE TABLE filler (data BLOB)`)
	for range 5 {
		mustExec(t, conn, `INSERT INTO filler VALUES (randomblob(1000000))`)
	}
	mustExec(t, conn, `CREATE TABLE entries (n INTEGER)`)
	mustExec(t, conn, `CREATE TABLE total (n INTEGER)`)
	mustExec(t, conn, `INSERT INTO total VALUES (0)`)

	ctx, stop := context.WithCancel(t.Context())
	var writes atomic.Int64
	done := make(chan error, 1)
	go func() {
		for ctx.Err() == nil {
			if err := addEntry(conn); err != nil {
				done <- err
				return
			}
			writes.Add(1)
		}
		done <- nil
	}()

	var during int64 // writes that finished while a backup ran
	for i := range 5 {
		dest := filepath.Join(dir, string(rune('a'+i))+".db")
		before := writes.Load()
		if _, err := Backup(t.Context(), path, dest); err != nil {
			t.Fatal(err)
		}
		during += writes.Load() - before

		restored, err := Open(t.Context(), dest)
		if err != nil {
			t.Fatal(err)
		}
		var rows, total int64
		if err := restored.QueryRow(`SELECT (SELECT count(*) FROM entries), (SELECT n FROM total)`).Scan(&rows, &total); err != nil {
			t.Fatal(err)
		}
		restored.Close()
		if rows != total || rows < before {
			t.Errorf("copy %d has %d entries and counts %d; %d were saved before it", i, rows, total, before)
		}
	}
	stop()
	if err := <-done; err != nil {
		t.Errorf("a write failed during a backup: %v", err)
	}
	if during == 0 {
		t.Error("nothing was written while a backup ran, so this tested nothing")
	}
}

func addEntry(conn *sql.DB) error {
	tx, err := conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO entries VALUES (1)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE total SET n = n + 1`); err != nil {
		return err
	}
	return tx.Commit()
}

func mustExec(t *testing.T, conn *sql.DB, query string) {
	t.Helper()
	if _, err := conn.ExecContext(t.Context(), query); err != nil {
		t.Fatal(err)
	}
}

// TestBackupOldVersion backs up a database of an old release before its
// upgrade: neither the database nor the copy may be migrated.
func TestBackupOldVersion(t *testing.T) {
	conn := openRelease(t, "v0.1.0")
	var path string
	if err := conn.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	version, err := Backup(t.Context(), path, filepath.Join(t.TempDir(), "copy.db"))
	if err != nil || version != 1 {
		t.Errorf("Backup = version %d, %v; want 1", version, err)
	}
	if now, err := schemaVersion(t.Context(), conn); err != nil || now != 1 {
		t.Errorf("the database is at version %d, %v; want 1", now, err)
	}
}

func TestBackupRefuses(t *testing.T) {
	tests := []struct {
		name string
		make func(t *testing.T, path string)
		want string // in the error
	}{
		{"missing", func(*testing.T, string) {}, "unable to open"},
		{"not a database", func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "not a database"},
		{"another program's database", func(t *testing.T, path string) {
			makeDB(t, path, func(conn *sql.DB) { mustExec(t, conn, `CREATE TABLE songs (id INTEGER)`) })
		}, "BiblioBud database"},
		{"no migrations", func(t *testing.T, path string) {
			makeDB(t, path, func(conn *sql.DB) { mustExec(t, conn, `CREATE TABLE schema_migrations (version INTEGER)`) })
		}, "no schema version"},
		{"row with a missing parent", func(t *testing.T, path string) {
			makeDB(t, path, func(conn *sql.DB) {
				if _, err := Migrate(t.Context(), conn); err != nil {
					t.Fatal(err)
				}
				conn.SetMaxOpenConns(1) // the pragma is per connection
				mustExec(t, conn, `PRAGMA foreign_keys = OFF`)
				mustExec(t, conn, `INSERT INTO shelves (user_id, name) VALUES (99, 'Lost')`)
			})
		}, "missing rows"},
		{"damaged index", func(t *testing.T, path string) {
			makeDB(t, path, func(conn *sql.DB) {
				if _, err := Migrate(t.Context(), conn); err != nil {
					t.Fatal(err)
				}
				conn.SetMaxOpenConns(1)
				mustExec(t, conn, `INSERT INTO users (username, password_hash, created_at) VALUES ('ada', 'x', '2026-01-01')`)
				// Empty one index behind SQLite's back.
				mustExec(t, conn, `PRAGMA writable_schema = ON`)
				mustExec(t, conn, `UPDATE sqlite_schema SET rootpage =
					(SELECT rootpage FROM sqlite_schema WHERE name = 'users_email_key') WHERE name = 'users_username_key'`)
			})
		}, "damaged"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "source.db")
			tt.make(t, path)
			_, err := Backup(t.Context(), path, filepath.Join(dir, "copy.db"))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Backup = %v, want an error with %q", err, tt.want)
			}
		})
	}
}

// makeDB creates a database at path, changes it with fill and closes it.
func makeDB(t *testing.T, path string, fill func(conn *sql.DB)) {
	t.Helper()
	conn, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fill(conn)
}
