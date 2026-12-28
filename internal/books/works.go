package books

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

// A Work is a book in the general sense, with its editions.
type Work struct {
	ID       int64
	Editions []Book // in the order they were stored, never empty
}

// querier is a *sql.DB or a *sql.Tx.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Editions returns every edition of a work, in the order they were stored.
// It is empty if no work has this id. The library package calls it with its
// own transaction.
func Editions(ctx context.Context, q querier, workID int64) ([]Book, error) {
	return scanBooks(q.QueryContext(ctx,
		`SELECT `+Columns("")+` FROM books WHERE work_id = $1 ORDER BY id`, workID))
}

// Editions returns every edition of a work, or ErrNotFound if no work has
// this id.
func (s *Service) Editions(ctx context.Context, workID int64) (Work, error) {
	eds, err := Editions(ctx, s.db, workID)
	if err == nil && len(eds) == 0 {
		err = ErrNotFound
	}
	return Work{ID: workID, Editions: eds}, err
}

// scanBooks reads and closes the rows of a query that selected Columns.
func scanBooks(rows *sql.Rows, err error) ([]Book, error) {
	if err != nil {
		return nil, fmt.Errorf("books: list: %w", err)
	}
	defer rows.Close()
	out := []Book{}
	for rows.Next() {
		b, err := Scan(rows)
		if err != nil {
			return nil, fmt.Errorf("books: list: %w", err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("books: list: %w", err)
	}
	return out, nil
}

// The three functions below change which editions make up a work. Only the
// library package's regroup calls them: people's entries and copies have to
// move in the same transaction.

// NewWork stores a work without editions and returns its id. The caller
// gives it one before committing.
func NewWork(ctx context.Context, tx *sql.Tx, now time.Time) (int64, error) {
	var id int64
	if err := tx.QueryRowContext(ctx,
		`INSERT INTO works (created_at) VALUES ($1) RETURNING id`, now.UTC()).Scan(&id); err != nil {
		return 0, fmt.Errorf("books: add work: %w", err)
	}
	return id, nil
}

// SetWork makes a book an edition of another work.
func SetWork(ctx context.Context, tx *sql.Tx, bookID, workID int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE books SET work_id = $1 WHERE id = $2`, workID, bookID); err != nil {
		return fmt.Errorf("books: set work: %w", err)
	}
	return nil
}

// DeleteWork deletes a work that has no editions left.
func DeleteWork(ctx context.Context, tx *sql.Tx, workID int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM works WHERE id = $1`, workID); err != nil {
		return fmt.Errorf("books: delete work: %w", err)
	}
	return nil
}

// Matches returns the ids of every other work that looks like the same book
// as bookID, oldest first (see LooksLike). These are only suggestions for a
// person to choose from. It returns ErrNotFound if the book doesn't exist.
func Matches(ctx context.Context, q querier, bookID int64) ([]int64, error) {
	own, err := scanBooks(q.QueryContext(ctx, `SELECT `+Columns("")+` FROM books WHERE id = $1`, bookID))
	if err != nil {
		return nil, err
	}
	if len(own) == 0 {
		return nil, ErrNotFound
	}
	return MatchesFor(ctx, q, own[0])
}

// MatchesFor is Matches for a book that need not be stored: b then has no
// WorkID.
func MatchesFor(ctx context.Context, q querier, b Book) ([]int64, error) {
	// SQL narrows the search down, and LooksLike decides. SQLite only
	// ignores the case of ASCII letters, so any other letter matches any
	// character.
	pattern := ""
	if words := titleWords(b.Title); len(words) > 0 {
		pattern = strings.Map(func(r rune) rune {
			if r > unicode.MaxASCII {
				return '_'
			}
			return r
		}, "%"+strings.Join(words[:min(len(words), maxSearchWords)], "%")+"%")
	}
	found, err := scanBooks(q.QueryContext(ctx,
		`SELECT `+Columns("")+` FROM books
		 WHERE work_id <> $1 AND (lower(title) LIKE $2 OR openlibrary_work <> '' AND openlibrary_work = $3)
		 ORDER BY work_id, id`,
		b.WorkID, pattern, b.OpenLibraryWork))
	if err != nil {
		return nil, err
	}
	var out []int64
	for _, other := range found {
		if (len(out) == 0 || out[len(out)-1] != other.WorkID) && LooksLike(b, other) {
			out = append(out, other.WorkID)
		}
	}
	return out, nil
}

// LooksLike reports whether two books are probably editions of one work:
// Open Library files them under the same one, or they have the same title
// and share an author, or one of the two has no author. Titles are compared
// without case, punctuation, a subtitle after ":" or anything in brackets.
func LooksLike(a, b Book) bool {
	if a.OpenLibraryWork != "" && a.OpenLibraryWork == b.OpenLibraryWork {
		return true
	}
	key := TitleKey(a.Title)
	return key != "" && key == TitleKey(b.Title) && mayShareAuthor(a.Authors, b.Authors)
}

// TitleKey is what LooksLike compares of a title, or "" if nothing is left
// of it.
func TitleKey(title string) string { return strings.Join(titleWords(title), " ") }

// titleWords returns the lowercase words of a title that LooksLike compares.
func titleWords(title string) []string {
	if i := strings.IndexAny(title, ":(["); i >= 0 {
		if words := splitWords(title[:i]); len(words) > 0 {
			return words
		}
	}
	return splitWords(title)
}

func splitWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	})
}

// mayShareAuthor reports whether two books have an author in common, or
// one of them has none to compare.
func mayShareAuthor(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return true
	}
	return slices.ContainsFunc(a, func(name string) bool { return hasAuthor(b, name) })
}

// hasAuthor reports whether authors has name. "J.R.R. Tolkien" and
// "J. R. R. Tolkien" are the same.
func hasAuthor(authors []string, name string) bool {
	key := func(s string) string { return strings.Join(splitWords(s), "") }
	return slices.ContainsFunc(authors, func(a string) bool { return key(a) == key(name) })
}

// addAuthor adds name to authors, unless hasAuthor finds it.
func addAuthor(authors []string, name string) []string {
	if hasAuthor(authors, name) {
		return authors
	}
	return append(authors, name)
}
