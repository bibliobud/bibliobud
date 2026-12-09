// Package dbtest gives tests a real, migrated database.
package dbtest

import (
	"database/sql"
	"path/filepath"
	"testing"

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
