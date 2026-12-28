// Package library holds each user's library: entries (user_books), the times
// they read each book, the copies they own, and their shelves and tags.
//
// The rules are in "Data model" and "Library" in docs/design.md. In
// short: a library entry is for a work, the book in the general sense, and
// each copy is of one edition of it. A work is in your library when its
// user_books row exists (the anchor), and adding a reading, copy, shelf
// entry or tag creates that row if it's missing. Owned is derived from
// copies. Removing a book is a hard delete that cascades to its readings,
// copies, shelf entries and tags. Shared books rows are only read.
//
// Callers know books by edition, so a bookID here is always an edition's
// id. The exported methods accept any edition of the work, and turn it into
// the work's id (workID): with workOf, ensureEntry, or a subquery when one
// statement does it all.
package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/bibliobud/bibliobud/internal/books"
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

// Rating is a number of stars, above 0 and up to MaxRating, kept exactly as
// it was given: 3.7 is fine. The zero value means no rating.
type Rating float64

// Valid reports whether r is a rating or none.
func (r Rating) Valid() bool { return r >= 0 && r <= MaxRating }

// Copy formats and conditions. "" means unspecified.
var (
	Formats    = []string{"hardcover", "paperback", "ebook", "audiobook", "other"}
	Conditions = []string{"new", "like_new", "very_good", "good", "fair", "poor"}
)

// Limits on input.
const (
	MaxNotes  = 10000 // characters, for entry and copy notes
	MaxRating = 5
)

// dateLayout is the format of calendar dates (started_on, finished_on,
// acquired_on), in and out.
const dateLayout = "2006-01-02"

// Entry is one work in a user's library. Book is the edition it shows,
// which need not be one the user owns. Rating is 0 and the dates are ""
// when unset. The dates, YYYY-MM-DD, are those of the newest reading.
type Entry struct {
	Book       books.Book
	Status     Status
	Rating     Rating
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

// Detail is an entry with every edition of the work, and the user's
// readings (newest first), copies, shelves and tags. The slices are never nil.
type Detail struct {
	Entry
	Editions []books.Book
	Readings []Reading
	Copies   []Copy
	Shelves  []Ref
	Tags     []Ref
}

// Copy is one copy that a user owns, of the edition BookID. AcquiredOn is
// "" or YYYY-MM-DD; Format and Condition are "" or one of Formats and
// Conditions.
type Copy struct {
	ID         int64
	WorkID     int64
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

// dateLabel is a YYYY-MM-DD date for people to read: "4 May 2025".
func dateLabel(s string) string {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return s
	}
	return t.Format("2 January 2006")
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
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// workOf returns the work that a book is an edition of, or ErrBookNotFound.
func workOf(ctx context.Context, q queryer, bookID int64) (int64, error) {
	var workID int64
	err := q.QueryRowContext(ctx, `SELECT work_id FROM books WHERE id = $1`, bookID).Scan(&workID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrBookNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("library: find work: %w", err)
	}
	return workID, nil
}

// ensureEntry creates the user's entry for the work of bookID if it is
// missing, showing that edition. It returns the work's id and whether it
// created the entry, or ErrBookNotFound if the book doesn't exist. Every
// path that adds something to a book in a library calls it first, inside
// its transaction: the anchor rule.
func (s *Service) ensureEntry(ctx context.Context, tx *sql.Tx, userID, bookID int64) (workID int64, created bool, err error) {
	return s.ensureEntryAt(ctx, tx, userID, bookID, s.now())
}

// ensureEntryAt is ensureEntry with the added_at to give a new entry.
func (s *Service) ensureEntryAt(ctx context.Context, tx *sql.Tx, userID, bookID int64, addedAt time.Time) (workID int64, created bool, err error) {
	workID, err = workOf(ctx, tx, bookID)
	if err != nil {
		return 0, false, err
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO user_books (user_id, work_id, book_id, added_at) VALUES ($1, $2, $3, $4)
		 ON CONFLICT (user_id, work_id) DO NOTHING`,
		userID, workID, bookID, addedAt.UTC())
	if err != nil {
		return 0, false, fmt.Errorf("library: add entry: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, false, fmt.Errorf("library: add entry: %w", err)
	}
	return workID, n == 1, nil
}
