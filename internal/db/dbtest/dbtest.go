// Package dbtest gives tests a real, migrated database.
package dbtest

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/db"
)

// Open returns a fully migrated database in a fresh file under
// t.TempDir(). It is closed when the test ends.
func Open(t testing.TB) *sql.DB {
	t.Helper()
	conn, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	if _, err := db.Migrate(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	return conn
}

// NewWork stores a work for a test to add editions (books rows) to, and
// returns its id. Work ids start at 1001, so they never match a book's id
// by chance, and code that swaps the two fails its test.
func NewWork(t testing.TB, conn *sql.DB) int64 {
	t.Helper()
	var id int64
	if err := conn.QueryRowContext(t.Context(),
		`INSERT INTO works (id, created_at)
		 SELECT COALESCE(MAX(id), 1000) + 1, $1 FROM works RETURNING id`, time.Now().UTC()).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
