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

// MaxMatches is how many works Matches returns at most.
const MaxMatches = 5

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

// Matches returns the works that look like the same book as bookID, oldest
// first and at most MaxMatches: an edition has the same title and shares an
// author, or one of the two has no author. Titles are compared without
// case, punctuation, a subtitle after ":" or anything in brackets. These
// are only suggestions for a person to choose from. It returns ErrNotFound
// if the book doesn't exist.
func (s *Service) Matches(ctx context.Context, bookID int64) ([]Work, error) {
	b, err := s.ByID(ctx, bookID)
	if err != nil {
		return nil, err
	}
	out := []Work{}
	words := titleWords(b.Title)
	if len(words) == 0 {
		return out, nil
	}
	// SQL narrows the search down, and the exact comparison is done here.
	// SQLite only ignores the case of ASCII letters, so any other letter
	// matches any character.
	pattern := strings.Map(func(r rune) rune {
		if r > unicode.MaxASCII {
			return '_'
		}
		return r
	}, "%"+strings.Join(words[:min(len(words), maxSearchWords)], "%")+"%")
	found, err := scanBooks(s.db.QueryContext(ctx,
		`SELECT `+Columns("")+` FROM books WHERE work_id <> $1 AND lower(title) LIKE $2 ORDER BY work_id, id`,
		b.WorkID, pattern))
	if err != nil {
		return nil, err
	}
	for _, other := range found {
		if len(out) == MaxMatches {
			break
		}
		if len(out) > 0 && out[len(out)-1].ID == other.WorkID {
			continue
		}
		if !slices.Equal(words, titleWords(other.Title)) || !mayShareAuthor(b.Authors, other.Authors) {
			continue
		}
		eds, err := Editions(ctx, s.db, other.WorkID)
		if err != nil {
			return nil, err
		}
		if len(eds) > 0 { // regrouped since the first query
			out = append(out, Work{ID: other.WorkID, Editions: eds})
		}
	}
	return out, nil
}

// titleWords returns the lowercase words of a title that Matches compares.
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
// one of them has none to compare. "J.R.R. Tolkien" and "J. R. R. Tolkien"
// are the same.
func mayShareAuthor(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return true
	}
	name := func(s string) string { return strings.Join(splitWords(s), "") }
	return slices.ContainsFunc(a, func(x string) bool {
		return slices.ContainsFunc(b, func(y string) bool { return name(x) == name(y) })
	})
}
