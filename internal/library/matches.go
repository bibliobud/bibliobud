package library

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/bibliobud/bibliobud/internal/books"
)

// MaxMatches is how many works Matches returns at most.
const MaxMatches = 5

// Match is another work that may be the same book as some edition.
type Match struct {
	Editions  []books.Book // every edition, oldest first, never empty
	InLibrary bool         // whether the user has it in their library
	Shown     books.Book   // the edition their entry shows, or the oldest
	Copies    []Copy       // the user's copies of it
}

// Matches returns the works that look like the same book as bookID, for a
// person to choose from: the ones the user owns first, then the rest of
// their library, then the others, each oldest first, at most MaxMatches.
// It returns ErrBookNotFound if the book doesn't exist.
func (s *Service) Matches(ctx context.Context, userID, bookID int64) ([]Match, error) {
	// One snapshot, so that a work regrouped meanwhile is listed whole or
	// not at all.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("library: begin matches: %w", err)
	}
	defer tx.Rollback()
	workIDs, err := books.Matches(ctx, tx, bookID)
	if errors.Is(err, books.ErrNotFound) {
		return nil, ErrBookNotFound
	}
	if err != nil {
		return nil, err
	}
	type candidate struct {
		workID int64
		entry  *Entry
	}
	var found []candidate
	for _, id := range workIDs {
		c := candidate{workID: id}
		e, err := s.entry(ctx, tx, userID, id)
		if err == nil {
			c.entry = &e
		} else if !errors.Is(err, ErrNotInLibrary) {
			return nil, err
		}
		found = append(found, c)
	}
	rank := func(c candidate) int {
		switch {
		case c.entry == nil:
			return 2
		case !c.entry.Owned():
			return 1
		}
		return 0
	}
	slices.SortStableFunc(found, func(a, b candidate) int { return cmp.Compare(rank(a), rank(b)) })

	out := []Match{}
	for _, c := range found[:min(len(found), MaxMatches)] {
		var m Match
		if m.Editions, err = books.Editions(ctx, tx, c.workID); err != nil {
			return nil, err
		}
		if m.Copies, err = copiesOf(ctx, tx, userID, c.workID); err != nil {
			return nil, err
		}
		m.Shown = m.Editions[0]
		if c.entry != nil {
			m.InLibrary, m.Shown = true, c.entry.Book
		}
		out = append(out, m)
	}
	return out, nil
}

// CanLink reports whether anyone may make this book an edition of another
// work: it is alone in its work and in nobody else's library. MoveEdition
// checks the same again. It returns ErrBookNotFound if the book doesn't
// exist.
func (s *Service) CanLink(ctx context.Context, userID, bookID int64) (bool, error) {
	workID, err := workOf(ctx, s.db, bookID)
	if err != nil {
		return false, err
	}
	alone, othersHaveIt, err := editionUse(ctx, s.db, userID, workID)
	return alone && !othersHaveIt, err
}

// editionUse reports whether a work has a single edition, and whether
// someone other than the user has the work in their library.
func editionUse(ctx context.Context, q queryer, userID, workID int64) (alone, othersHaveIt bool, err error) {
	if err := q.QueryRowContext(ctx,
		`SELECT (SELECT count(*) FROM books WHERE work_id = $1) = 1,
		        EXISTS (SELECT 1 FROM user_books WHERE work_id = $1 AND user_id <> $2)`,
		workID, userID).Scan(&alone, &othersHaveIt); err != nil {
		return false, false, fmt.Errorf("library: check edition: %w", err)
	}
	return alone, othersHaveIt, nil
}

// Found is one search result: a book in the general sense, shown by one of
// its editions.
type Found struct {
	Book     books.Book
	Editions int // how many it has
	// InLibrary is whether the user has it in their library.
	InLibrary bool
}

// Search is books.Search with one result per work. It shows the edition
// that the user's library shows, or else the oldest one that matches. An
// ISBN always shows the edition it belongs to.
func (s *Service) Search(ctx context.Context, userID int64, q string, limit int) ([]Found, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("library: begin search: %w", err)
	}
	defer tx.Rollback()
	bs, err := books.SearchWorks(ctx, tx, q, limit)
	if err != nil {
		return nil, err
	}
	_, isbnErr := books.NormalizeISBN(strings.TrimSpace(q))
	out := make([]Found, 0, len(bs))
	for _, b := range bs {
		f := Found{Book: b}
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM books WHERE work_id = $1`, b.WorkID).Scan(&f.Editions); err != nil {
			return nil, fmt.Errorf("library: count editions: %w", err)
		}
		e, err := s.entry(ctx, tx, userID, b.WorkID)
		switch {
		case err == nil:
			f.InLibrary = true
			if isbnErr != nil {
				f.Book = e.Book
			}
		case !errors.Is(err, ErrNotInLibrary):
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// LikelyMatch is a pair of books in one library that may be editions of
// the same book. The user may link Book to the work of Other.
type LikelyMatch struct {
	Book, Other books.Book
}

// LikelyMatches looks for books in the user's library that may be the same
// as one of bookIDs, which are in it too. It returns at most limit pairs,
// and leaves out those that only the server's owner could link.
func (s *Service) LikelyMatches(ctx context.Context, userID int64, bookIDs []int64, limit int) ([]LikelyMatch, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+books.Columns("b")+` FROM user_books ub JOIN books b ON b.work_id = ub.work_id
		 WHERE ub.user_id = $1 ORDER BY b.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("library: list editions: %w", err)
	}
	var all []books.Book
	if err := eachRow(rows, func() error {
		b, err := books.Scan(rows)
		all = append(all, b)
		return err
	}); err != nil {
		return nil, fmt.Errorf("library: list editions: %w", err)
	}
	// Books that LooksLike could match are under the same title or the same
	// Open Library work, so only those are compared.
	groups := map[string][]books.Book{}
	keys := func(b books.Book) (out []string) {
		if k := books.TitleKey(b.Title); k != "" {
			out = append(out, "title "+k)
		}
		if b.OpenLibraryWork != "" {
			out = append(out, "work "+b.OpenLibraryWork)
		}
		return out
	}
	for _, b := range all {
		for _, k := range keys(b) {
			groups[k] = append(groups[k], b)
		}
	}
	wanted := map[int64]bool{}
	for _, id := range bookIDs {
		wanted[id] = true
	}
	var out []LikelyMatch
	type pair struct{ a, b int64 }
	seen := map[pair]bool{} // works already compared, the lower id first
	for _, b := range all {
		if !wanted[b.ID] {
			continue
		}
		for _, k := range keys(b) {
			for _, other := range groups[k] {
				p := pair{min(b.WorkID, other.WorkID), max(b.WorkID, other.WorkID)}
				if p.a == p.b || seen[p] || !books.LooksLike(b, other) {
					continue
				}
				seen[p] = true
				m := LikelyMatch{Book: b, Other: other}
				ok, err := s.CanLink(ctx, userID, b.ID)
				if err == nil && !ok {
					m = LikelyMatch{Book: other, Other: b}
					ok, err = s.CanLink(ctx, userID, other.ID)
				}
				if err != nil {
					return nil, err
				}
				if ok {
					if out = append(out, m); len(out) == limit {
						return out, nil
					}
				}
			}
		}
	}
	return out, nil
}
