package db_test

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/db/dbtest"
)

// fixture is a migrated database with helpers for the schema tests.
type fixture struct {
	t  *testing.T
	db *sql.DB
}

func newFixture(t *testing.T) *fixture {
	return &fixture{t: t, db: dbtest.Open(t)}
}

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.ExecContext(f.t.Context(), query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

// fails asserts that query is rejected by a constraint.
func (f *fixture) fails(query string, args ...any) {
	f.t.Helper()
	_, err := f.db.ExecContext(f.t.Context(), query, args...)
	if err == nil {
		f.t.Fatalf("%s %v: succeeded, want a constraint error", query, args)
	}
	if !strings.Contains(err.Error(), "constraint") {
		f.t.Fatalf("%s %v: %v, want a constraint error", query, args, err)
	}
}

func (f *fixture) id(query string, args ...any) int64 {
	f.t.Helper()
	var id int64
	if err := f.db.QueryRowContext(f.t.Context(), query+" RETURNING id", args...).Scan(&id); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
	return id
}

func (f *fixture) count(table string) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRowContext(f.t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *fixture) user(name string) int64 {
	f.t.Helper()
	return f.id(`INSERT INTO users (username, email, password_hash, created_at) VALUES ($1, $2, 'x', $3)`,
		name, name+"@example.com", now)
}

func (f *fixture) book(isbn any) int64 {
	f.t.Helper()
	return f.id(`INSERT INTO books (isbn13, title, source, created_at) VALUES ($1, 'Dune', 'manual', $2)`, isbn, now)
}

func (f *fixture) addToLibrary(user, book int64) {
	f.t.Helper()
	f.exec(`INSERT INTO user_books (user_id, book_id, added_at) VALUES ($1, $2, $3)`, user, book, now)
}

func (f *fixture) shelf(user int64, name string) int64 {
	f.t.Helper()
	return f.id(`INSERT INTO shelves (user_id, name) VALUES ($1, $2)`, user, name)
}

func (f *fixture) tag(user int64, name string) int64 {
	f.t.Helper()
	return f.id(`INSERT INTO tags (user_id, name) VALUES ($1, $2)`, user, name)
}

const (
	insertCopy      = `INSERT INTO copies (user_id, book_id) VALUES ($1, $2)`
	insertShelfBook = `INSERT INTO shelf_books (shelf_id, user_id, book_id, added_at) VALUES ($1, $2, $3, $4)`
	insertBookTag   = `INSERT INTO book_tags (user_id, book_id, tag_id) VALUES ($1, $2, $3)`
)

func TestBooksISBN(t *testing.T) {
	f := newFixture(t)
	f.book("9780441013593")
	f.fails(`INSERT INTO books (isbn13, title, source, created_at) VALUES ($1, 'Dup', 'manual', $2)`, "9780441013593", now)
	f.fails(`INSERT INTO books (isbn13, title, source, created_at) VALUES ($1, 'Short', 'manual', $2)`, "044101359", now)
	f.fails(`INSERT INTO books (isbn13, title, source, created_at) VALUES ($1, 'Empty', 'manual', $2)`, "", now)

	// Any number of books can have no ISBN.
	f.book(nil)
	f.book(nil)
	if n := f.count("books"); n != 3 {
		t.Fatalf("books = %d, want 3", n)
	}
}

func TestBooksChecks(t *testing.T) {
	f := newFixture(t)
	f.fails(`INSERT INTO books (title, source, created_at) VALUES ('', 'manual', $1)`, now)
	f.fails(`INSERT INTO books (title, source, created_at) VALUES ('T', '', $1)`, now)
	f.fails(`INSERT INTO books (title, source, created_at) VALUES ('T', 'manual', $1)`, nil)
	f.fails(`INSERT INTO books (title, source, created_at, page_count) VALUES ('T', 'manual', $1, 0)`, now)
	for _, src := range []string{"openlibrary", "manual", "goodreads", "hardcover"} {
		f.exec(`INSERT INTO books (title, source, created_at) VALUES ('T', $1, $2)`, src, now)
	}

	var authors, publisher string
	if err := f.db.QueryRowContext(t.Context(), `SELECT authors, publisher FROM books LIMIT 1`).Scan(&authors, &publisher); err != nil {
		t.Fatal(err)
	}
	if authors != "[]" || publisher != "" {
		t.Fatalf("defaults: authors=%q publisher=%q", authors, publisher)
	}
}

func TestUsersUniqueIgnoringCase(t *testing.T) {
	f := newFixture(t)
	f.user("alice")
	const q = `INSERT INTO users (username, email, password_hash, created_at) VALUES ($1, $2, 'x', $3)`
	f.fails(q, "ALICE", "other@example.com", now)
	f.fails(q, "bob", "Alice@Example.com", now)
	f.fails(q, "", "e@example.com", now)
	f.exec(q, "bob", "bob@example.com", now)

	// Email is optional: NULL for any number of users, but never blank.
	f.exec(q, "carol", nil, now)
	f.exec(q, "dave", nil, now)
	f.fails(q, "erin", "", now)
}

func TestUserBooksChecks(t *testing.T) {
	f := newFixture(t)
	u, b := f.user("alice"), f.book(nil)
	f.addToLibrary(u, b)
	f.fails(`INSERT INTO user_books (user_id, book_id, added_at) VALUES ($1, $2, $3)`, u, b, now)

	for _, s := range []any{"wanted", "reading", "read", "dnf", nil} {
		f.exec(`UPDATE user_books SET status = $1`, s)
	}
	f.fails(`UPDATE user_books SET status = 'owned'`)

	for _, r := range []any{1, 5, nil} {
		f.exec(`UPDATE user_books SET rating = $1`, r)
	}
	f.fails(`UPDATE user_books SET rating = 0`)
	f.fails(`UPDATE user_books SET rating = 6`)

	f.exec(`UPDATE user_books SET started_on = $1, finished_on = $2`, "2026-01-01", "2026-02-01")
	var started, finished time.Time
	if err := f.db.QueryRowContext(t.Context(), `SELECT started_on, finished_on FROM user_books`).Scan(&started, &finished); err != nil {
		t.Fatal(err)
	}
	if !started.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) || finished.Month() != time.February {
		t.Fatalf("dates = %v, %v", started, finished)
	}

	// Unknown user or book.
	f.fails(`INSERT INTO user_books (user_id, book_id, added_at) VALUES ($1, 999, $2)`, u, now)
	f.fails(`INSERT INTO user_books (user_id, book_id, added_at) VALUES (999, $1, $2)`, b, now)
}

func TestNamesUniquePerUserIgnoringCase(t *testing.T) {
	f := newFixture(t)
	alice, bob := f.user("alice"), f.user("bob")
	for _, table := range []string{"shelves", "tags"} {
		q := `INSERT INTO ` + table + ` (user_id, name) VALUES ($1, $2)`
		f.exec(q, alice, "Favorites")
		f.fails(q, alice, "favorites")
		f.fails(q, alice, "")
		f.exec(q, bob, "favorites") // another user's names don't collide
	}
}

func TestSessions(t *testing.T) {
	f := newFixture(t)
	u := f.user("alice")
	hash := strings.Repeat("ab", 32)
	const q = `INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`
	f.exec(q, hash, u, now, now.Add(time.Hour))
	f.fails(q, hash, u, now, now.Add(time.Hour))
	f.fails(q, "short", u, now, now.Add(time.Hour))
	f.fails(q, strings.Repeat("cd", 32), 999, now, now.Add(time.Hour))

	var n int
	if err := f.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM sessions WHERE expires_at > $1`, now).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("unexpired sessions = %d, want 1", n)
	}
}

// TestLibraryAnchor checks that copies, shelf entries and tags need the
// book to be in the user's library, and can't use another user's shelf or
// tag.
func TestLibraryAnchor(t *testing.T) {
	f := newFixture(t)
	alice, bob := f.user("alice"), f.user("bob")
	b := f.book(nil)
	aliceShelf, aliceTag := f.shelf(alice, "s"), f.tag(alice, "t")
	bobShelf, bobTag := f.shelf(bob, "s"), f.tag(bob, "t")

	// Not in alice's library yet.
	f.fails(insertCopy, alice, b)
	f.fails(insertShelfBook, aliceShelf, alice, b, now)
	f.fails(insertBookTag, alice, b, aliceTag)

	f.addToLibrary(alice, b)
	f.exec(insertCopy, alice, b)
	f.exec(insertShelfBook, aliceShelf, alice, b, now)
	f.exec(insertBookTag, alice, b, aliceTag)

	// Bob's shelf and tag can't hold alice's entry.
	f.fails(insertShelfBook, bobShelf, alice, b, now)
	f.fails(insertShelfBook, bobShelf, bob, b, now)
	f.fails(insertBookTag, alice, b, bobTag)
	f.fails(insertBookTag, bob, b, bobTag)

	// Duplicates.
	f.fails(insertShelfBook, aliceShelf, alice, b, now)
	f.fails(insertBookTag, alice, b, aliceTag)
}

func TestRemoveFromLibraryCascades(t *testing.T) {
	f := newFixture(t)
	alice, bob := f.user("alice"), f.user("bob")
	b := f.book(nil)
	shelf, tag := f.shelf(alice, "s"), f.tag(alice, "t")
	f.addToLibrary(alice, b)
	f.exec(insertCopy, alice, b)
	f.exec(insertCopy, alice, b)
	f.exec(insertShelfBook, shelf, alice, b, now)
	f.exec(insertBookTag, alice, b, tag)

	// Bob has the same book; his entry must survive.
	bobShelf := f.shelf(bob, "s")
	f.addToLibrary(bob, b)
	f.exec(insertCopy, bob, b)
	f.exec(insertShelfBook, bobShelf, bob, b, now)

	f.exec(`DELETE FROM user_books WHERE user_id = $1 AND book_id = $2`, alice, b)

	for table, want := range map[string]int{
		"user_books":  1, // bob's
		"copies":      1, // bob's
		"shelf_books": 1, // bob's
		"book_tags":   0,
		"shelves":     2, // shelves and tags themselves stay
		"tags":        1,
		"books":       1, // shared book stays
	} {
		if got := f.count(table); got != want {
			t.Errorf("%s = %d, want %d", table, got, want)
		}
	}
}

func TestDeleteShelfAndTagRemoveOnlyLinks(t *testing.T) {
	f := newFixture(t)
	u, b := f.user("alice"), f.book(nil)
	shelf, tag := f.shelf(u, "s"), f.tag(u, "t")
	f.addToLibrary(u, b)
	f.exec(insertShelfBook, shelf, u, b, now)
	f.exec(insertBookTag, u, b, tag)

	f.exec(`DELETE FROM shelves WHERE id = $1`, shelf)
	f.exec(`DELETE FROM tags WHERE id = $1`, tag)

	for table, want := range map[string]int{"shelf_books": 0, "book_tags": 0, "user_books": 1} {
		if got := f.count(table); got != want {
			t.Errorf("%s = %d, want %d", table, got, want)
		}
	}
}

func TestSharedBookCannotBeDeletedWhileUsed(t *testing.T) {
	f := newFixture(t)
	u, b := f.user("alice"), f.book(nil)
	f.addToLibrary(u, b)
	f.fails(`DELETE FROM books WHERE id = $1`, b)

	f.exec(`DELETE FROM user_books WHERE book_id = $1`, b)
	f.exec(`DELETE FROM books WHERE id = $1`, b)
}

func TestDeleteUserCascades(t *testing.T) {
	f := newFixture(t)
	alice, bob := f.user("alice"), f.user("bob")
	b := f.book(nil)
	for _, u := range []int64{alice, bob} {
		shelf, tag := f.shelf(u, "s"), f.tag(u, "t")
		f.addToLibrary(u, b)
		f.exec(insertCopy, u, b)
		f.exec(insertShelfBook, shelf, u, b, now)
		f.exec(insertBookTag, u, b, tag)
		f.exec(`INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES ($1, $2, $3, $3)`,
			strings.Repeat(string(rune('a'+u)), 64), u, now)
	}

	f.exec(`DELETE FROM users WHERE id = $1`, alice)

	for _, table := range []string{"sessions", "user_books", "copies", "shelves", "shelf_books", "tags", "book_tags"} {
		if got := f.count(table); got != 1 {
			t.Errorf("%s = %d, want 1 (bob's)", table, got)
		}
	}
	if got := f.count("books"); got != 1 {
		t.Errorf("books = %d, want 1", got)
	}
}

func TestCopyDefaults(t *testing.T) {
	f := newFixture(t)
	u, b := f.user("alice"), f.book(nil)
	f.addToLibrary(u, b)
	id := f.id(insertCopy, u, b)

	var signed bool
	var format string
	if err := f.db.QueryRowContext(t.Context(), `SELECT signed, format FROM copies WHERE id = $1`, id).Scan(&signed, &format); err != nil {
		t.Fatal(err)
	}
	if signed || format != "" {
		t.Fatalf("signed=%v format=%q, want false and empty", signed, format)
	}
	f.exec(`UPDATE copies SET signed = $1, acquired_on = $2 WHERE id = $3`, true, "2025-12-25", id)
	if err := f.db.QueryRowContext(t.Context(), `SELECT signed FROM copies WHERE id = $1`, id).Scan(&signed); err != nil {
		t.Fatal(err)
	}
	if !signed {
		t.Fatal("signed = false after setting true")
	}
}
