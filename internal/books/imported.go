package books

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// AddImported stores a book read from another service's export. Like Open
// Library data, it is trimmed to fit rather than rejected: over-long text
// is shortened and an out-of-range year or page count dropped. A book
// with the same ISBN is never changed; AddImported returns the stored one
// instead, with created false.
func (s *Service) AddImported(ctx context.Context, nb NewBook) (b Book, created bool, err error) {
	sanitize(&nb, s.now().Year()+1)
	b, err = s.Add(ctx, nb)
	var exists *ExistsError
	if errors.As(err, &exists) {
		b, err = s.ByID(ctx, exists.ID)
		return b, false, err
	}
	if err != nil {
		return Book{}, false, err
	}
	return b, true, nil
}

// FindUnnumbered returns the stored book without an ISBN whose title and
// authors are exactly these (after trimming, as Add stores them), or
// ErrNotFound. When several match, it returns the oldest. Imports use it
// so that re-importing a row without an ISBN finds the book it created
// the first time instead of adding another.
func (s *Service) FindUnnumbered(ctx context.Context, title string, authors []string) (Book, error) {
	nb := NewBook{Title: title, Authors: authors}
	sanitize(&nb, s.now().Year()+1)
	if nb.Authors == nil {
		nb.Authors = []string{}
	}
	enc, err := encodeAuthors(nb.Authors)
	if err != nil {
		return Book{}, err
	}
	b, err := Scan(s.db.QueryRowContext(ctx,
		`SELECT `+Columns("")+` FROM books WHERE isbn13 IS NULL AND title = $1 AND authors = $2 ORDER BY id LIMIT 1`,
		nb.Title, enc))
	if errors.Is(err, sql.ErrNoRows) {
		return Book{}, ErrNotFound
	}
	if err != nil {
		return Book{}, fmt.Errorf("books: find unnumbered: %w", err)
	}
	return b, nil
}
