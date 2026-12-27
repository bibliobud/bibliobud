// What the server's owner needs to correct groupings: which works may be
// duplicates, and what joining or separating them does to people's
// libraries.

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

// ErrChanged means that a change would no longer do what the owner was shown.
var ErrChanged = errors.New("the books have changed since they were shown")

// JoinPreview is what joining two works means, for the owner to confirm.
// The numbers are of people, the owner included.
type JoinPreview struct {
	From, Into               books.Work
	HaveFrom, HaveInto, Both int
}

// JoinShown is what the owner was shown before joining two works.
type JoinShown struct {
	Editions []int64 // every edition of both works
	Both     int     // how many people have both
}

// PreviewJoin tells what JoinWorks(bookID, into) would do. If the books are
// in the same work already, From and Into are equal. It returns
// ErrBookNotFound if either book doesn't exist.
func (s *Service) PreviewJoin(ctx context.Context, bookID, into int64) (JoinPreview, error) {
	var p JoinPreview
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		var err error
		if p.From, err = workWithEditions(ctx, tx, bookID); err != nil {
			return err
		}
		if p.Into, err = workWithEditions(ctx, tx, into); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx,
			`SELECT (SELECT count(*) FROM user_books WHERE work_id = $1),
			        (SELECT count(*) FROM user_books WHERE work_id = $2)`,
			p.From.ID, p.Into.ID).Scan(&p.HaveFrom, &p.HaveInto); err != nil {
			return fmt.Errorf("library: count readers: %w", err)
		}
		p.Both, err = haveBoth(ctx, tx, p.From.ID, p.Into.ID)
		return err
	})
	return p, err
}

// haveBoth counts the people with an entry on both works. A join makes
// their two entries one.
func haveBoth(ctx context.Context, tx *sql.Tx, a, b int64) (n int, err error) {
	if err := tx.QueryRowContext(ctx,
		`SELECT count(*) FROM user_books
		 WHERE work_id = $1 AND user_id IN (SELECT user_id FROM user_books WHERE work_id = $2)`,
		a, b).Scan(&n); err != nil {
		return 0, fmt.Errorf("library: count people with both: %w", err)
	}
	return n, nil
}

// SeparatePreview is what giving an edition a work of its own means, for
// the owner to confirm. The numbers are of people, the owner included.
type SeparatePreview struct {
	Work  books.Work // the edition's work now
	Have  int        // whose library shows the edition, or who has a copy of it
	Split int        // of those, who have other editions too and get two entries
}

// PreviewSeparate tells what SeparateEdition would do. It returns
// ErrBookNotFound if the book doesn't exist.
func (s *Service) PreviewSeparate(ctx context.Context, bookID int64) (SeparatePreview, error) {
	var p SeparatePreview
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		var err error
		if p.Work, err = workWithEditions(ctx, tx, bookID); err != nil {
			return err
		}
		// Details follow the edition the entry shows and copies follow their
		// own, so an entry splits if it shows this edition and has copies of
		// others, or the other way round (see regroupUser).
		if err := tx.QueryRowContext(ctx,
			`SELECT count(*), coalesce(sum(CASE WHEN shown = 0 OR other_copies > 0 THEN 1 ELSE 0 END), 0)
			 FROM (SELECT CASE WHEN ub.book_id = $1 THEN 1 ELSE 0 END AS shown,
			              (SELECT count(*) FROM copies c WHERE c.user_id = ub.user_id AND c.book_id = $1) AS its_copies,
			              (SELECT count(*) FROM copies c WHERE c.user_id = ub.user_id AND c.work_id = $2 AND c.book_id <> $1) AS other_copies
			       FROM user_books ub WHERE ub.work_id = $2) AS readers
			 WHERE shown = 1 OR its_copies > 0`,
			bookID, p.Work.ID).Scan(&p.Have, &p.Split); err != nil {
			return fmt.Errorf("library: count readers: %w", err)
		}
		return nil
	})
	return p, err
}

// SeparateEdition gives an edition a work of its own. If it is alone in its
// work already, it changes nothing. What happens to people's libraries is
// described at regroup. shown is every edition of its work that the owner
// was shown; if that has changed, it returns ErrChanged. It returns
// ErrBookNotFound if the book doesn't exist. Only the server's owner may do
// this; the caller checks that.
func (s *Service) SeparateEdition(ctx context.Context, bookID int64, shown []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("library: begin separate: %w", err)
	}
	defer tx.Rollback()
	from, err := workWithEditions(ctx, tx, bookID)
	if err != nil {
		return err
	}
	if len(from.Editions) == 1 {
		return nil
	}
	if !sameEditions(from.Editions, shown) {
		return ErrChanged
	}
	to, err := books.NewWork(ctx, tx, s.now())
	if err != nil {
		return err
	}
	if err := s.regroup(ctx, tx, []int64{bookID}, from.ID, to); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("library: commit separate: %w", err)
	}
	return nil
}

// Duplicate is two works that look like the same book. Book and Other are
// the editions that look alike.
type Duplicate struct {
	Book  books.Book // of the newer work
	Other books.Book // of the older work
}

// Duplicates lists every two works on this server that look like the same
// book (see books.LooksLike), by title. Three copies of one book give three
// pairs, and joining one pair leaves one. Leaving a pair out because its
// works both look like a third could hide a real duplicate: "Poems" without
// an author looks like the "Poems" of every author.
func (s *Service) Duplicates(ctx context.Context) ([]Duplicate, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+books.Columns("")+` FROM books ORDER BY id`)
	all, err := scanBooks(rows, err)
	if err != nil {
		return nil, err
	}
	age := map[int64]int{} // each work's place by its oldest edition
	for _, b := range all {
		if _, ok := age[b.WorkID]; !ok {
			age[b.WorkID] = len(age)
		}
	}
	index := newTwinIndex(all)
	type pair struct{ newer, older int64 }
	seen := map[pair]bool{}
	out := []Duplicate{}
	for _, b := range all {
		for _, other := range index.twins(b) {
			p := pair{b.WorkID, other.WorkID}
			if age[p.older] > age[p.newer] || seen[p] {
				continue // the first is found from the other side
			}
			seen[p] = true
			out = append(out, Duplicate{Book: b, Other: other})
		}
	}
	slices.SortStableFunc(out, func(a, b Duplicate) int {
		return cmp.Or(
			strings.Compare(books.TitleKey(a.Book.Title), books.TitleKey(b.Book.Title)),
			cmp.Compare(a.Book.ID, b.Book.ID),
			cmp.Compare(a.Other.ID, b.Other.ID))
	})
	return out, nil
}

// twinIndex finds the books in a list that look like the same book as
// another, without comparing each with all: they have the same title or the
// same Open Library work.
type twinIndex map[string][]books.Book

func newTwinIndex(all []books.Book) twinIndex {
	index := twinIndex{}
	for _, b := range all {
		for _, k := range twinKeys(b) {
			index[k] = append(index[k], b)
		}
	}
	return index
}

func twinKeys(b books.Book) (keys []string) {
	if k := books.TitleKey(b.Title); k != "" {
		keys = append(keys, "title "+k)
	}
	if b.OpenLibraryWork != "" {
		keys = append(keys, "work "+b.OpenLibraryWork)
	}
	return keys
}

// twins returns the books of other works that look like b. One that has
// both the title and the Open Library work is in it twice.
func (index twinIndex) twins(b books.Book) (out []books.Book) {
	for _, k := range twinKeys(b) {
		for _, other := range index[k] {
			if other.WorkID != b.WorkID && books.LooksLike(b, other) {
				out = append(out, other)
			}
		}
	}
	return out
}

func workWithEditions(ctx context.Context, tx *sql.Tx, bookID int64) (books.Work, error) {
	id, err := workOf(ctx, tx, bookID)
	if err != nil {
		return books.Work{}, err
	}
	editions, err := books.Editions(ctx, tx, id)
	return books.Work{ID: id, Editions: editions}, err
}

// sameEditions reports whether ids are exactly these editions, in any order.
func sameEditions(editions []books.Book, ids []int64) bool {
	var have []int64
	for _, b := range editions {
		have = append(have, b.ID)
	}
	ids = slices.Clone(ids)
	slices.Sort(have)
	slices.Sort(ids)
	return slices.Equal(have, ids)
}

func scanBooks(rows *sql.Rows, err error) ([]books.Book, error) {
	if err != nil {
		return nil, fmt.Errorf("library: list books: %w", err)
	}
	var out []books.Book
	if err := eachRow(rows, func() error {
		b, err := books.Scan(rows)
		out = append(out, b)
		return err
	}); err != nil {
		return nil, fmt.Errorf("library: list books: %w", err)
	}
	return out, nil
}

// readTx runs fn on one snapshot of the database.
func (s *Service) readTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("library: begin read: %w", err)
	}
	defer tx.Rollback()
	return fn(tx)
}
