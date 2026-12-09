// Package library holds each user's library: entries (user_books), the
// copies they own, and read access to the shelves and tags on an entry.
//
// The rules are in "Data model" and "Library" in docs/design.md. In
// short: a book is in your library when its user_books row exists (the
// anchor), and adding a copy creates that row if it's missing. Owned is
// derived from copies. Removing a book is a hard delete that cascades to
// its copies, shelf entries and tags. Shared books rows are only read.
package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"
)

// Service implements the library on top of the database.
type Service struct {
	db  *sql.DB
	now func() time.Time
}

// New returns a Service storing data in db, which must already be
// migrated.
func New(db *sql.DB) *Service {
	return &Service{db: db, now: time.Now}
}

var (
	// ErrBookNotFound means no book has the given id.
	ErrBookNotFound = errors.New("no such book")
	// ErrNotInLibrary means the book exists but isn't in the user's
	// library.
	ErrNotInLibrary = errors.New("book is not in your library")
	// ErrCopyNotFound means the user has no copy with the given id.
	ErrCopyNotFound = errors.New("no such copy")
	// ErrInvalidCursor means a list cursor could not be decoded.
	ErrInvalidCursor = errors.New("invalid cursor")
)

// ValidationError reports a bad value for one input field. Its message is
// written for the person who typed the value, without the field name.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

// Status is a reading status. The zero value means no status.
type Status string

// Reading statuses.
const (
	StatusNone    Status = ""
	StatusWanted  Status = "wanted"
	StatusReading Status = "reading"
	StatusRead    Status = "read"
	StatusDNF     Status = "dnf"
)

// Statuses lists the statuses an entry can have, besides none.
var Statuses = []Status{StatusWanted, StatusReading, StatusRead, StatusDNF}

// Valid reports whether s is one of Statuses or none.
func (s Status) Valid() bool { return s == StatusNone || slices.Contains(Statuses, s) }

// Label is s for people to read.
func (s Status) Label() string {
	switch s {
	case StatusWanted:
		return "Want to read"
	case StatusReading:
		return "Reading"
	case StatusRead:
		return "Read"
	case StatusDNF:
		return "Did not finish"
	}
	return "No status"
}

// Copy formats and conditions. "" means unspecified.
var (
	Formats    = []string{"hardcover", "paperback", "ebook", "audiobook", "other"}
	Conditions = []string{"new", "like_new", "very_good", "good", "fair", "poor"}
)

// Limits on input.
const (
	MaxNotes  = 10000 // characters, for entry and copy notes
	MinRating = 1
	MaxRating = 5
)

// dateLayout is the format of calendar dates (started_on, finished_on,
// acquired_on), in and out.
const dateLayout = "2006-01-02"

// Book is the part of a shared books row the library shows. Optional
// numbers are 0 and optional text is "" when unknown.
type Book struct {
	ID            int64
	ISBN13        string
	Title         string
	Authors       []string
	Publisher     string
	PublishedYear int
	PageCount     int
	CoverURL      string
}

// Entry is one book in a user's library. Rating is 0 and the dates are ""
// when unset; dates are YYYY-MM-DD.
type Entry struct {
	Book       Book
	Status     Status
	Rating     int
	StartedOn  string
	FinishedOn string
	Notes      string
	AddedAt    time.Time
	CopyCount  int
}

// Owned reports whether the user has at least one copy of the book.
func (e Entry) Owned() bool { return e.CopyCount > 0 }

// Ref names a shelf or tag.
type Ref struct {
	ID   int64
	Name string
}

// Detail is an entry with its copies, shelves and tags. The slices are
// never nil.
type Detail struct {
	Entry
	Copies  []Copy
	Shelves []Ref
	Tags    []Ref
}

// Copy is one copy of a book that a user owns. AcquiredOn is "" or
// YYYY-MM-DD; Format and Condition are "" or one of Formats and
// Conditions.
type Copy struct {
	ID         int64
	BookID     int64
	Format     string
	Condition  string
	Signed     bool
	AcquiredOn string
	Notes      string
}

func validateDate(field, s string) error {
	if s == "" {
		return nil
	}
	t, err := time.Parse(dateLayout, s)
	if err != nil || t.Format(dateLayout) != s {
		return &ValidationError{field, "must be a date written YYYY-MM-DD"}
	}
	return nil
}

func validateNotes(field, s string) error {
	if !utf8.ValidString(s) {
		return &ValidationError{field, "is not valid text"}
	}
	if utf8.RuneCountInString(s) > MaxNotes {
		return &ValidationError{field, fmt.Sprintf("must be at most %d characters", MaxNotes)}
	}
	return nil
}

func validateChoice(field, s string, allowed []string) error {
	if s != "" && !slices.Contains(allowed, s) {
		return &ValidationError{field, "is not one of the allowed values"}
	}
	return nil
}

// nullDate turns "" into NULL and passes a YYYY-MM-DD string through.
func nullDate(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func formatDate(t sql.NullTime) string {
	if !t.Valid {
		return ""
	}
	return t.Time.UTC().Format(dateLayout)
}

type scanner interface {
	Scan(dest ...any) error
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const bookColumns = `b.id, b.isbn13, b.title, b.authors, b.publisher, b.published_year, b.page_count, b.cover_url`

// scanBook scans bookColumns, followed by extra destinations.
func scanBook(row scanner, extra ...any) (Book, error) {
	var b Book
	var isbn sql.NullString
	var authors string
	var year, pages sql.NullInt64
	dest := append([]any{&b.ID, &isbn, &b.Title, &authors, &b.Publisher, &year, &pages, &b.CoverURL}, extra...)
	if err := row.Scan(dest...); err != nil {
		return Book{}, err
	}
	b.ISBN13 = isbn.String
	b.PublishedYear = int(year.Int64)
	b.PageCount = int(pages.Int64)
	if err := json.Unmarshal([]byte(authors), &b.Authors); err != nil {
		return Book{}, fmt.Errorf("book %d: bad authors JSON: %w", b.ID, err)
	}
	if b.Authors == nil {
		b.Authors = []string{}
	}
	return b, nil
}

// Book returns the shared book with id, whether or not it is in anyone's
// library.
func (s *Service) Book(ctx context.Context, id int64) (Book, error) {
	b, err := scanBook(s.db.QueryRowContext(ctx, `SELECT `+bookColumns+` FROM books b WHERE b.id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Book{}, ErrBookNotFound
	}
	if err != nil {
		return Book{}, fmt.Errorf("library: get book: %w", err)
	}
	return b, nil
}

// ensureEntry creates the user_books row for (userID, bookID) if it is
// missing, and reports whether it did. It returns ErrBookNotFound if the
// book doesn't exist. Every path that adds something to a book in a
// library calls it first, inside its transaction: the anchor rule.
func (s *Service) ensureEntry(ctx context.Context, tx *sql.Tx, userID, bookID int64) (bool, error) {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM books WHERE id = $1)`, bookID).Scan(&exists); err != nil {
		return false, fmt.Errorf("library: check book: %w", err)
	}
	if !exists {
		return false, ErrBookNotFound
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO user_books (user_id, book_id, added_at) VALUES ($1, $2, $3)
		 ON CONFLICT (user_id, book_id) DO NOTHING`,
		userID, bookID, s.now().UTC())
	if err != nil {
		return false, fmt.Errorf("library: add entry: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("library: add entry: %w", err)
	}
	return n == 1, nil
}
