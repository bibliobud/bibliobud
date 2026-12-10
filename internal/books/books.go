// Package books holds the shared book records: the Book type, ISBN
// validation, the books table and the Open Library client.
//
// The rules are in "Data model" and "Book metadata" in docs/design.md. In
// short: there is one row per edition, shared by every user; ISBNs are
// stored as ISBN-13; and rows are only ever added, never changed or
// deleted. Lookup by ISBN checks the table first, then Open Library, and
// stores what it finds.
package books

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Where a book's metadata came from: the books.source column.
const (
	SourceOpenLibrary = "openlibrary"
	SourceManual      = "manual"
	SourceGoodreads   = "goodreads"
	SourceHardcover   = "hardcover"
)

// Limits on book fields. Open Library data longer than these is
// shortened; manual entries that break them are rejected.
const (
	MaxTitleLen     = 500 // characters
	MaxPublisherLen = 200 // characters
	MaxAuthorLen    = 200 // characters, per author
	MaxAuthors      = 50
	MaxPageCount    = 100000
)

// coverPrefix is the only place cover images are linked from.
const coverPrefix = "https://covers.openlibrary.org/"

// Book is one edition. Zero PublishedYear or PageCount means unknown, and
// ISBN13 is "" for a book without an ISBN.
type Book struct {
	ID            int64
	ISBN13        string
	Title         string
	Authors       []string
	Publisher     string
	PublishedYear int
	PageCount     int
	CoverURL      string
	Source        string
	CreatedAt     time.Time
}

// NewBook is a book to add. ISBN may be an ISBN-10 or ISBN-13, with or
// without hyphens, or "" for none.
type NewBook struct {
	ISBN          string
	Title         string
	Authors       []string
	Publisher     string
	PublishedYear int
	PageCount     int
	CoverURL      string
	Source        string
}

var (
	// ErrNotFound means no such book: not stored here and, for a lookup,
	// unknown to Open Library too.
	ErrNotFound = errors.New("book not found")
	// ErrUnavailable means Open Library could not be reached or failed.
	// The book can still be entered by hand.
	ErrUnavailable = errors.New("open library is unavailable")
)

// ValidationError reports a bad value for one field of a NewBook. Its
// message is written for the person who typed the value.
type ValidationError struct {
	Field   string // "isbn", "title", "authors", "publisher", "published_year", "page_count", "cover_url" or "source"
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

// ExistsError means a book with the same ISBN is already stored. Books
// are never overwritten; ID is the stored one.
type ExistsError struct {
	ID int64
}

func (e *ExistsError) Error() string {
	return fmt.Sprintf("a book with this ISBN already exists (id %d)", e.ID)
}

// Options configures a Service.
type Options struct {
	// OpenLibraryURL is the base URL of Open Library. Empty means
	// https://openlibrary.org; tests point it at an httptest.Server.
	OpenLibraryURL string
	// HTTPClient makes the Open Library requests. Nil means a client with
	// DefaultTimeout.
	HTTPClient *http.Client
	// RequestInterval is the minimum gap between Open Library requests.
	// Zero means Open Library's published limit: one request a second, or
	// three with a Contact. Tests make it tiny.
	RequestInterval time.Duration
	// Contact is an email sent to Open Library in the User-Agent, or ""
	// for none. Open Library allows identified clients three requests a
	// second instead of one. It names whoever runs the server, so it is
	// opt-in. It must pass ValidateContact.
	Contact string
}

// DefaultTimeout bounds each Open Library request, so a slow upstream
// fails fast and the user can enter the book by hand instead.
const DefaultTimeout = 5 * time.Second

// Service stores books and fetches their metadata. It owns its Open
// Library rate limiter, negative cache and metrics, so a process should
// build one and share it.
type Service struct {
	db  *sql.DB
	ol  *openLibrary
	now func() time.Time
}

// New returns a Service storing books in db, which must already be
// migrated. It fails only if opts.Contact is not a bare email address.
func New(db *sql.DB, opts Options) (*Service, error) {
	if err := ValidateContact(opts.Contact); err != nil {
		return nil, fmt.Errorf("books: contact: %w", err)
	}
	interval := opts.RequestInterval
	if interval <= 0 {
		interval = intervalFor(opts.Contact)
	}
	s := &Service{db: db, now: time.Now}
	base := opts.OpenLibraryURL
	if base == "" {
		base = "https://openlibrary.org"
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: DefaultTimeout}
	}
	base = strings.TrimSuffix(base, "/")
	s.ol = &openLibrary{
		base:      base,
		client:    client,
		userAgent: userAgentFor(opts.Contact),
		now:       func() time.Time { return s.now() },
		state:     newState(interval, time.Now, sleepCtx),
	}
	return s, nil
}
