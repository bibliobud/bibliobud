// Package importer imports other services' library exports.
//
// Each source (goodreads, hardcover, …) is a subpackage that parses its
// CSV into Records. This package applies them: it finds or stores each
// book, then records the entry, shelves, tags and copy in the user's
// library. The rules are in "Import" in docs/design.md. It holds no SQL;
// that stays in the books and library packages.
package importer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
)

// Limits on one import.
const (
	MaxRows         = 50000 // data rows in a file
	MaxListedErrors = 1000  // row errors listed in a Result; the rest are only counted
	maxReadCount    = 100   // readings added for a book's ReadCount
)

// Record is one row of an export, normalized by its source's parser.
// Empty strings and zero numbers mean "not given"; the import never
// clears a value because a field is empty.
type Record struct {
	Row int // spreadsheet row number: the header is row 1

	ISBN13    string // as written; checked and normalized by the import
	ISBN10    string
	Title     string
	Authors   []string
	Publisher string
	Year      int
	Pages     int

	Status     library.Status
	Rating     library.Rating // 0 for none
	StartedOn  string         // YYYY-MM-DD
	FinishedOn string         // YYYY-MM-DD
	ReadCount  int            // how often the user read it; 0 if not given
	AddedOn    string         // YYYY-MM-DD: when it was added at the source
	Notes      string
	Shelves    []string
	Tags       []string
	Owned      bool
	Format     string // copy format when Owned: "" or one of library.Formats

	// Skip, if not empty, says why the row is not imported. It counts
	// as skipped, not failed.
	Skip string

	// Invalid, if not empty, says why the row can't be imported. It
	// counts as failed, and the message is listed.
	Invalid string
}

// RowError is a problem with one row. The row may still have been
// imported without the field the message names.
type RowError struct {
	Row     int
	Message string
}

// ParseFunc reads a whole export. It returns the records to import, the
// problems it found in single rows (those rows are still returned when
// usable), and a *FormatError if the file can't be read as this source's
// export at all.
type ParseFunc func(io.Reader) ([]Record, []RowError, error)

// Source is one service whose exports can be imported.
type Source struct {
	Name       string // in the URL: /import/{name}
	Label      string // for people: "Goodreads"
	BookSource string // books.source for the books it adds
	Parse      ParseFunc
}

// FormatError means the file isn't a readable export of the chosen
// source: not CSV, a required column missing, or too many rows.
type FormatError struct {
	Message string
}

func (e *FormatError) Error() string { return e.Message }

// Result is the outcome of one import.
type Result struct {
	Created int // entries added to the library
	Updated int // entries that were already there
	Skipped int // rows the source marks as not to import
	Failed  int // rows that could not be imported at all
	// Errors lists up to MaxListedErrors problems, by row; ErrorCount is
	// how many there were in all.
	Errors     []RowError
	ErrorCount int
	// Replaced lists every rating that the file's replaced, because the user
	// may have set it by hand. It has no limit: nothing else keeps the old one.
	Replaced []ReplacedRating
	// Matches lists books in the user's library that may be other editions
	// of the ones this import added, at most MaxListedMatches. An import never
	// links editions by itself.
	Matches []library.LikelyMatch
}

// ReplacedRating is a rating that an import changed from Old to New.
type ReplacedRating struct {
	Book     books.Book
	Old, New library.Rating
}

// MaxListedMatches is how many likely matches a Result lists.
const MaxListedMatches = 20

func (r *Result) addError(row int, msg string) {
	r.ErrorCount++
	if len(r.Errors) < MaxListedErrors {
		r.Errors = append(r.Errors, RowError{row, msg})
	}
}

// Service imports exports into users' libraries.
type Service struct {
	books   *books.Service
	lib     *library.Service
	sources []Source
	now     func() time.Time
}

// New returns a Service that imports from sources, in the order given
// (the web page lists them that way). Names must be unique.
func New(booksSvc *books.Service, lib *library.Service, sources ...Source) *Service {
	seen := map[string]bool{}
	for _, src := range sources {
		if src.Name == "" || seen[src.Name] || src.Parse == nil {
			panic("importer: bad or duplicate source " + src.Name)
		}
		seen[src.Name] = true
	}
	return &Service{books: booksSvc, lib: lib, sources: sources, now: time.Now}
}

// Sources returns the sources, in order.
func (s *Service) Sources() []Source { return s.sources }

// Source returns the source with this name.
func (s *Service) Source(name string) (Source, bool) {
	for _, src := range s.sources {
		if src.Name == name {
			return src, true
		}
	}
	return Source{}, false
}

// Import reads an export from src and applies it to the user's library.
// It returns a *FormatError for a file it can't read, r's error if
// reading fails, or a database or context error. Problems with single
// rows are reported in the Result, not as an error. The whole file is
// read before the first row is applied. Each row is committed on its
// own, so after a database or context error the Result still counts the
// rows applied before it, which stay in the library.
func (s *Service) Import(ctx context.Context, userID int64, src Source, r io.Reader) (Result, error) {
	recs, rowErrs, err := src.Parse(r)
	if err != nil {
		return Result{}, err
	}
	res := Result{Errors: []RowError{}}
	for _, e := range rowErrs {
		res.addError(e.Row, e.Message)
	}
	full := map[int64]bool{} // works that an earlier row was applied to in full
	var added []int64        // books that this import put in the library
	for _, rec := range recs {
		if err := ctx.Err(); err != nil {
			return res.sorted(), err // rows so far are committed; say how many
		}
		if rec.Skip != "" {
			res.Skipped++
			continue
		}
		if rec.Invalid != "" {
			res.Failed++
			res.addError(rec.Row, rec.Invalid)
			continue
		}
		bookID, created, err := s.apply(ctx, userID, src, rec, full, &res)
		if err == nil && created {
			added = append(added, bookID)
		}
		var rowErr rowError
		switch {
		case errors.As(err, &rowErr):
			res.Failed++
			res.addError(rec.Row, rowErr.msg)
		case err != nil:
			return res.sorted(), err // as above: earlier rows stay
		case created:
			res.Created++
		default:
			res.Updated++
		}
	}
	if len(added) > 0 {
		if res.Matches, err = s.lib.LikelyMatches(ctx, userID, added, MaxListedMatches); err != nil {
			return res.sorted(), err
		}
	}
	return res.sorted(), nil
}

// Applied is how many rows the import committed to the library.
func (r Result) Applied() int { return r.Created + r.Updated }

// sorted orders r's errors by row, keeping each row's in the order found.
func (r Result) sorted() Result {
	slices.SortStableFunc(r.Errors, func(a, b RowError) int { return cmp.Compare(a.Row, b.Row) })
	return r
}

// rowError fails one row without stopping the import.
type rowError struct{ msg string }

func (e rowError) Error() string { return e.msg }

// apply imports one record, and returns the book it was for and whether the
// library entry is new. Only one row is applied in full to a work: the
// first for the edition that the entry shows. Rows for its other editions,
// and repeated ones, only add to it; otherwise the last row would win and
// the values of the others would be lost. full holds the works that had
// their row. Errors that concern only this row come back as rowError;
// anything else stops the import.
func (s *Service) apply(ctx context.Context, userID int64, src Source, rec Record, full map[int64]bool, res *Result) (bookID int64, created bool, err error) {
	// Check the entry before the book: a row the library would reject
	// must not leave a new book behind.
	in := entryFor(rec)
	if err := in.Validate(); err != nil {
		return 0, false, libraryRowError(err)
	}
	b, err := s.findOrAddBook(ctx, src, rec, res)
	if err != nil {
		return 0, false, err
	}
	in.FillOnly = full[b.WorkID]
	done, err := s.lib.Import(ctx, userID, b.ID, in)
	if err != nil {
		return 0, false, libraryRowError(err)
	}
	if !done.FilledOnly {
		full[b.WorkID] = true
	}
	if done.ReplacedRating != 0 {
		res.Replaced = append(res.Replaced, ReplacedRating{Book: b, Old: done.ReplacedRating, New: rec.Rating})
	}
	if len(done.Kept) > 0 {
		reason := "your library shows another edition of this book"
		if in.FillOnly {
			reason = "an earlier row is for the same book"
		}
		res.addError(rec.Row, reason+", so this was left out: "+strings.Join(done.Kept, ", "))
	}
	if done.KeptDate != "" {
		res.addError(rec.Row, "you have another date for this reading, so this was left out: "+done.KeptDate)
	}
	return b.ID, done.Created, nil
}

// libraryRowError turns a *library.ValidationError into a rowError and
// returns any other error as it is.
func libraryRowError(err error) error {
	var ve *library.ValidationError
	if errors.As(err, &ve) {
		field := map[string]string{
			"started_on": "start date", "finished_on": "finish date", "acquired_on": "date acquired",
		}[ve.Field]
		if field == "" {
			field = ve.Field
		}
		return rowError{field + " " + ve.Message}
	}
	return err
}

// entryFor is what the import records in the library for rec.
func entryFor(rec Record) library.ImportEntry {
	var in library.ImportEntry
	if rec.Status != library.StatusNone {
		in.Patch.Status = &rec.Status
	}
	if rec.Rating != 0 {
		in.Patch.Rating = &rec.Rating
	}
	in.Reading = library.ReadingDates{StartedOn: rec.StartedOn, FinishedOn: rec.FinishedOn}
	// Once says no more than the status and the dates do.
	if rec.ReadCount > 1 {
		in.ReadCount = min(rec.ReadCount, maxReadCount)
	}
	if notes := truncate(strings.TrimSpace(rec.Notes), library.MaxNotes); notes != "" {
		in.Patch.Notes = &notes
	}
	if rec.AddedOn != "" {
		// Noon UTC keeps the calendar day in every time zone a page
		// might show it in.
		if t, err := time.Parse(time.DateOnly, rec.AddedOn); err == nil {
			in.AddedAt = t.Add(12 * time.Hour)
		}
	}
	in.Shelves = cleanNames(rec.Shelves)
	in.Tags = cleanNames(rec.Tags)
	if rec.Owned {
		in.Copy = &library.CopyInput{Format: rec.Format}
	}
	return in
}

// findOrAddBook matches the record to a stored book by ISBN-13, then
// ISBN-10, or for a row without an ISBN by exact title and authors, and
// stores a new book when none matches. Books are never changed.
func (s *Service) findOrAddBook(ctx context.Context, src Source, rec Record, res *Result) (books.Book, error) {
	var isbns []string
	for _, raw := range []string{rec.ISBN13, rec.ISBN10} {
		if raw = strings.TrimSpace(raw); raw == "" {
			continue
		}
		isbn, err := books.NormalizeISBN(raw)
		if err != nil {
			res.addError(rec.Row, fmt.Sprintf("ignored ISBN %q: not a valid ISBN", raw))
			continue
		}
		isbns = append(isbns, isbn)
	}
	for _, isbn := range isbns {
		b, err := s.books.ByISBN(ctx, isbn)
		if err == nil {
			return b, nil
		}
		if !errors.Is(err, books.ErrNotFound) {
			return books.Book{}, err
		}
	}

	nb := books.NewBook{
		Title:         rec.Title,
		Authors:       rec.Authors,
		Publisher:     rec.Publisher,
		PublishedYear: rec.Year,
		PageCount:     rec.Pages,
		Source:        src.BookSource,
	}
	if strings.TrimSpace(nb.Title) == "" {
		return books.Book{}, rowError{"title: is required for a book that isn't stored yet"}
	}
	if len(isbns) > 0 {
		nb.ISBN = isbns[0]
	} else {
		b, err := s.books.FindUnnumbered(ctx, nb.Title, nb.Authors)
		if err == nil {
			return b, nil
		}
		if !errors.Is(err, books.ErrNotFound) {
			return books.Book{}, err
		}
	}
	b, _, err := s.books.AddImported(ctx, nb)
	var ve *books.ValidationError
	if errors.As(err, &ve) {
		return books.Book{}, rowError{ve.Field + ": " + ve.Message}
	}
	return b, err
}

// cleanNames makes shelf and tag names fit: control characters become
// spaces and long names are shortened. Blank names are dropped.
func cleanNames(names []string) []string {
	var out []string
	for _, n := range names {
		n = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, strings.ToValidUTF8(n, ""))
		if n = truncate(strings.TrimSpace(n), library.MaxNameLength); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// truncate shortens s to at most n characters.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n]))
}
