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

// edition is a stored book and its work.
type edition struct{ book, work int64 }

// book stores a book that is the only edition of a new work.
func (f *fixture) book(isbn any) edition {
	f.t.Helper()
	return f.editionOf(dbtest.NewWork(f.t, f.db), isbn)
}

func (f *fixture) editionOf(work int64, isbn any) edition {
	f.t.Helper()
	return edition{work: work, book: f.id(
		`INSERT INTO books (work_id, isbn13, title, source, created_at) VALUES ($1, $2, 'Dune', 'manual', $3)`, work, isbn, now)}
}

func (f *fixture) addToLibrary(user int64, e edition) {
	f.t.Helper()
	f.exec(insertEntry, user, e.work, e.book, now)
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
	insertEntry     = `INSERT INTO user_books (user_id, work_id, book_id, added_at) VALUES ($1, $2, $3, $4)`
	insertReading   = `INSERT INTO readings (user_id, work_id, started_on, finished_on) VALUES ($1, $2, $3, $4)`
	insertCopy      = `INSERT INTO copies (user_id, work_id, book_id) VALUES ($1, $2, $3)`
	insertShelfBook = `INSERT INTO shelf_books (shelf_id, user_id, work_id, added_at) VALUES ($1, $2, $3, $4)`
	insertBookTag   = `INSERT INTO book_tags (user_id, work_id, tag_id) VALUES ($1, $2, $3)`
)

func TestBooksISBN(t *testing.T) {
	f := newFixture(t)
	w := dbtest.NewWork(t, f.db)
	f.book("9780441013593")
	f.fails(`INSERT INTO books (work_id, isbn13, title, source, created_at) VALUES ($1, $2, 'Dup', 'manual', $3)`, w, "9780441013593", now)
	f.fails(`INSERT INTO books (work_id, isbn13, title, source, created_at) VALUES ($1, $2, 'Short', 'manual', $3)`, w, "044101359", now)
	f.fails(`INSERT INTO books (work_id, isbn13, title, source, created_at) VALUES ($1, $2, 'Empty', 'manual', $3)`, w, "", now)

	// Any number of books can have no ISBN.
	f.book(nil)
	f.book(nil)
	if n := f.count("books"); n != 3 {
		t.Fatalf("books = %d, want 3", n)
	}
}

func TestBooksChecks(t *testing.T) {
	f := newFixture(t)
	w := dbtest.NewWork(t, f.db)
	f.fails(`INSERT INTO books (work_id, title, source, created_at) VALUES ($1, '', 'manual', $2)`, w, now)
	f.fails(`INSERT INTO books (work_id, title, source, created_at) VALUES ($1, 'T', '', $2)`, w, now)
	f.fails(`INSERT INTO books (work_id, title, source, created_at) VALUES ($1, 'T', 'manual', $2)`, w, nil)
	f.fails(`INSERT INTO books (work_id, title, source, created_at, page_count) VALUES ($1, 'T', 'manual', $2, 0)`, w, now)
	for _, src := range []string{"openlibrary", "manual", "goodreads", "hardcover"} {
		f.exec(`INSERT INTO books (work_id, title, source, created_at) VALUES ($1, 'T', $2, $3)`, w, src, now)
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
	f.fails(insertEntry, u, b.work, b.book, now)

	for _, s := range []any{"wanted", "reading", "read", "dnf", nil} {
		f.exec(`UPDATE user_books SET status = $1`, s)
	}
	f.fails(`UPDATE user_books SET status = 'owned'`)

	for _, r := range []any{0.5, 1, 1.5, 2, 2.5, 3, 3.5, 4, 4.5, 5, 3.7, nil} {
		f.exec(`UPDATE user_books SET rating = $1`, r)
	}
	for _, r := range []any{0, -1, 5.01, "good"} {
		f.fails(`UPDATE user_books SET rating = $1`, r)
	}

	f.exec(insertReading, u, b.work, "2026-01-01", "2026-02-01")
	var started, finished time.Time
	if err := f.db.QueryRowContext(t.Context(), `SELECT started_on, finished_on FROM readings`).Scan(&started, &finished); err != nil {
		t.Fatal(err)
	}
	if !started.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) || finished.Month() != time.February {
		t.Fatalf("dates = %v, %v", started, finished)
	}

	// Unknown user or book.
	f.fails(insertEntry, u, 999, b.book, now)
	f.fails(insertEntry, 999, b.work, b.book, now)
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
	f.fails(insertCopy, alice, b.work, b.book)
	f.fails(insertShelfBook, aliceShelf, alice, b.work, now)
	f.fails(insertBookTag, alice, b.work, aliceTag)

	f.addToLibrary(alice, b)
	f.exec(insertCopy, alice, b.work, b.book)
	f.exec(insertShelfBook, aliceShelf, alice, b.work, now)
	f.exec(insertBookTag, alice, b.work, aliceTag)

	// Bob's shelf and tag can't hold alice's entry.
	f.fails(insertShelfBook, bobShelf, alice, b.work, now)
	f.fails(insertShelfBook, bobShelf, bob, b.work, now)
	f.fails(insertBookTag, alice, b.work, bobTag)
	f.fails(insertBookTag, bob, b.work, bobTag)

	// Duplicates.
	f.fails(insertShelfBook, aliceShelf, alice, b.work, now)
	f.fails(insertBookTag, alice, b.work, aliceTag)
}

func TestRemoveFromLibraryCascades(t *testing.T) {
	f := newFixture(t)
	alice, bob := f.user("alice"), f.user("bob")
	b := f.book(nil)
	shelf, tag := f.shelf(alice, "s"), f.tag(alice, "t")
	f.addToLibrary(alice, b)
	f.exec(insertCopy, alice, b.work, b.book)
	f.exec(insertCopy, alice, b.work, b.book)
	f.exec(insertReading, alice, b.work, nil, "2026-02-01")
	f.exec(insertShelfBook, shelf, alice, b.work, now)
	f.exec(insertBookTag, alice, b.work, tag)

	// Bob has the same book; his entry must survive.
	bobShelf := f.shelf(bob, "s")
	f.addToLibrary(bob, b)
	f.exec(insertCopy, bob, b.work, b.book)
	f.exec(insertReading, bob, b.work, nil, nil)
	f.exec(insertShelfBook, bobShelf, bob, b.work, now)

	f.exec(`DELETE FROM user_books WHERE user_id = $1 AND work_id = $2`, alice, b.work)

	for table, want := range map[string]int{
		"user_books":  1, // bob's
		"copies":      1, // bob's
		"readings":    1, // bob's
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
	f.exec(insertShelfBook, shelf, u, b.work, now)
	f.exec(insertBookTag, u, b.work, tag)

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
	f.fails(`DELETE FROM books WHERE id = $1`, b.book)

	f.exec(`DELETE FROM user_books WHERE book_id = $1`, b.book)
	f.exec(`DELETE FROM books WHERE id = $1`, b.book)
}

// TestEditionMustBelongToWork checks that an entry and a copy can only
// name an edition of their own work. That is checked at commit, so one
// transaction can move an edition with everything that uses it.
func TestEditionMustBelongToWork(t *testing.T) {
	f := newFixture(t)
	u := f.user("alice")
	hardback, other := f.book(nil), f.book(nil)
	paperback := f.editionOf(hardback.work, nil)
	f.addToLibrary(u, hardback)
	f.exec(insertCopy, u, hardback.work, paperback.book)

	f.fails(insertCopy, u, hardback.work, other.book)
	f.fails(insertEntry, u, other.work, hardback.book, now)
	f.fails(`UPDATE user_books SET book_id = $1`, other.book)
	f.fails(`UPDATE books SET work_id = $1 WHERE id = $2`, other.work, paperback.book)
	f.fails(`DELETE FROM works WHERE id = $1`, hardback.work)

	tx, err := f.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, step := range []struct {
		query string
		args  []any
	}{
		{`UPDATE books SET work_id = $1 WHERE id = $2`, []any{other.work, paperback.book}},
		{insertEntry, []any{u, other.work, paperback.book, now}},
		{`UPDATE copies SET work_id = $1 WHERE book_id = $2`, []any{other.work, paperback.book}},
	} {
		if _, err := tx.ExecContext(t.Context(), step.query, step.args...); err != nil {
			t.Fatalf("%s: %v", step.query, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("moving an edition with its copy: %v", err)
	}
}

func TestDeleteUserCascades(t *testing.T) {
	f := newFixture(t)
	alice, bob := f.user("alice"), f.user("bob")
	b := f.book(nil)
	for _, u := range []int64{alice, bob} {
		shelf, tag := f.shelf(u, "s"), f.tag(u, "t")
		f.addToLibrary(u, b)
		f.exec(insertCopy, u, b.work, b.book)
		f.exec(insertShelfBook, shelf, u, b.work, now)
		f.exec(insertBookTag, u, b.work, tag)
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
	id := f.id(insertCopy, u, b.work, b.book)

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
