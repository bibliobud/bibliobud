package db

import (
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// releases are the released versions whose databases are in testdata.
var releases = []string{"v0.1.0", "v0.2.0"}

// openRelease returns a database made by a released version, not upgraded.
func openRelease(t *testing.T, version string) *sql.DB {
	t.Helper()
	dump, err := os.ReadFile("testdata/" + version + ".sql")
	if err != nil {
		t.Fatal(err)
	}
	conn := openRaw(t)
	if _, err := conn.ExecContext(t.Context(), string(dump)); err != nil {
		t.Fatal(err)
	}
	return conn
}

// rows returns a query's rows as text, sorted. Each value is shown with its
// SQLite type, so that NULL, empty text and 0 stay apart.
func rows(t *testing.T, conn *sql.DB, query string) []string {
	t.Helper()
	res, err := conn.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer res.Close()
	cols, err := res.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for res.Next() {
		vals, dest := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			dest[i] = &vals[i]
		}
		if err := res.Scan(dest...); err != nil {
			t.Fatal(err)
		}
		var row strings.Builder
		for i, v := range vals {
			fmt.Fprintf(&row, "%s=%T(%v) ", cols[i], v, v)
		}
		out = append(out, row.String())
	}
	if err := res.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// TestUpgradeKeepsEverything upgrades databases made by released versions
// and compares every stored value.
func TestUpgradeKeepsEverything(t *testing.T) {
	// Each query reads all of a table's columns as they were. Where the
	// upgrade renamed book_id to work_id, after finds the book again.
	tables := []struct{ name, before, after string }{
		{"books", `SELECT id, isbn13, title, authors, publisher, published_year, page_count,
			cover_url, source, created_at FROM books`, ""},
		{"users", `SELECT id, username, email, password_hash, created_at FROM users`, ""},
		{"sessions", `SELECT token_hash, user_id, created_at, expires_at FROM sessions`, ""},
		// Ratings became decimals: 4 is now 4.0.
		{"user_books", `SELECT user_id, book_id, status, CAST(rating AS REAL) AS rating, started_on, finished_on,
			notes, added_at FROM user_books`,
			// The dates moved to the first reading.
			`SELECT user_id, book_id, status, rating, started_on, finished_on, notes, added_at
			 FROM user_books LEFT JOIN readings USING (user_id, work_id)`},
		// An entry without dates has no reading.
		{"readings", `SELECT user_id, book_id, started_on, finished_on FROM user_books
			WHERE started_on IS NOT NULL OR finished_on IS NOT NULL`,
			`SELECT user_id, b.id AS book_id, started_on, finished_on FROM readings JOIN books b USING (work_id)`},
		{"copies", `SELECT id, user_id, book_id, format, condition, signed, acquired_on, notes FROM copies`, ""},
		{"shelves", `SELECT id, user_id, name, position FROM shelves`, ""},
		{"tags", `SELECT id, user_id, name FROM tags`, ""},
		{"shelf_books", `SELECT shelf_id, user_id, book_id, added_at FROM shelf_books`,
			`SELECT shelf_id, user_id, b.id AS book_id, added_at
			 FROM shelf_books l JOIN (SELECT id, work_id FROM books) b ON b.work_id = l.work_id`},
		{"book_tags", `SELECT user_id, book_id, tag_id FROM book_tags`,
			`SELECT user_id, b.id AS book_id, tag_id FROM book_tags l JOIN books b ON b.work_id = l.work_id`},
	}
	for _, version := range releases {
		t.Run(version, func(t *testing.T) {
			conn := openRelease(t, version)
			before := map[string][]string{}
			for _, table := range tables {
				before[table.name] = rows(t, conn, table.before)
				if len(before[table.name]) == 0 {
					t.Fatalf("the %s database has no %s to compare", version, table.name)
				}
			}

			if _, err := Migrate(t.Context(), conn); err != nil {
				t.Fatal(err)
			}

			for _, table := range tables {
				query := table.after
				if query == "" {
					query = table.before
				}
				if after := rows(t, conn, query); !slices.Equal(after, before[table.name]) {
					t.Errorf("%s changed:\nbefore %q\nafter  %q", table.name, before[table.name], after)
				}
			}
			// Every book has a work of its own: nothing was joined.
			books := len(before["books"])
			for _, query := range []string{`SELECT id FROM works`, `SELECT DISTINCT work_id FROM books`} {
				if got := len(rows(t, conn, query)); got != books {
					t.Errorf("%s: %d rows, want %d, one per book", query, got, books)
				}
			}
			for _, check := range []string{
				`PRAGMA foreign_key_check`,
				`SELECT name FROM sqlite_schema WHERE sql LIKE '%new_%'`,
			} {
				if got := rows(t, conn, check); len(got) != 0 {
					t.Errorf("%s: %q, want nothing", check, got)
				}
			}
		})
	}
}

// TestFailedUpgradeChangesNothing makes the works migration fail at one of
// its last statements, after it has dropped the old tables. The database
// must stay as it was, without 0002_owner either: v0.2.0 refuses to open a
// database with a migration it doesn't know.
func TestFailedUpgradeChangesNothing(t *testing.T) {
	conn := openRelease(t, "v0.2.0")
	// An index with the name of one the migration creates at the end.
	if _, err := conn.ExecContext(t.Context(), `CREATE INDEX copies_book_id_idx ON users (created_at)`); err != nil {
		t.Fatal(err)
	}
	state := func() []string {
		all := rows(t, conn, `SELECT type, name, sql FROM sqlite_schema`)
		for _, table := range []string{"schema_migrations", "books", "users", "sessions", "user_books",
			"copies", "shelves", "shelf_books", "tags", "book_tags"} {
			all = append(all, rows(t, conn, `SELECT * FROM `+table)...)
		}
		return all
	}
	before := state()

	_, err := Migrate(t.Context(), conn)
	if err == nil || !strings.Contains(err.Error(), "0003_works") || !strings.Contains(err.Error(), "copies_book_id_idx") {
		t.Fatalf("Migrate = %v, want 0003_works to fail on the index", err)
	}
	if after := state(); !slices.Equal(after, before) {
		t.Errorf("the failed upgrade changed the database:\nbefore %q\nafter  %q", before, after)
	}

	// With the cause gone, the same database upgrades.
	if _, err := conn.ExecContext(t.Context(), `DROP INDEX copies_book_id_idx`); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(t.Context(), conn); err != nil {
		t.Errorf("upgrade after the fix: %v", err)
	}
}

// TestUpgradeRefusesBrokenLinks checks that a database with a row that
// points at nothing, which only editing it by hand can cause, fails to
// upgrade rather than losing the row.
func TestUpgradeRefusesBrokenLinks(t *testing.T) {
	conn := openRelease(t, "v0.2.0")
	conn.SetMaxOpenConns(1) // the PRAGMAs apply to one connection
	if _, err := conn.ExecContext(t.Context(), `
PRAGMA foreign_keys = OFF;
INSERT INTO user_books (user_id, book_id, notes, added_at) VALUES (1, 999, 'orphan', '2026-01-02 00:00:00+00:00');
PRAGMA foreign_keys = ON;`); err != nil {
		t.Fatal(err)
	}
	if _, err := Migrate(t.Context(), conn); err == nil || !strings.Contains(err.Error(), "0003_works") {
		t.Fatalf("Migrate = %v, want 0003_works to fail", err)
	}
	if got := rows(t, conn, `SELECT notes FROM user_books WHERE book_id = 999`); len(got) != 1 {
		t.Errorf("the entry is gone: %q", got)
	}
}
