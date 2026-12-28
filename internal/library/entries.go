package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/bibliobud/bibliobud/internal/books"
)

var entryColumns = books.Columns("b") + `,
	ub.status, ub.rating, newest.started_on, newest.finished_on, ub.notes, ub.added_at,
	(SELECT count(*) FROM copies c WHERE c.user_id = ub.user_id AND c.work_id = ub.work_id)`

// entryFrom joins each entry to the edition it shows and to the user's
// newest reading, if there is one.
const entryFrom = ` FROM user_books ub JOIN books b ON b.id = ub.book_id
	LEFT JOIN readings newest ON newest.id = (
		SELECT id FROM readings WHERE user_id = ub.user_id AND work_id = ub.work_id` + newestFirst + ` LIMIT 1)`

func scanEntry(row scanner) (Entry, error) {
	var e Entry
	var status sql.NullString
	var rating sql.NullFloat64
	var started, finished sql.NullTime
	b, err := books.Scan(row, &status, &rating, &started, &finished, &e.Notes, &e.AddedAt, &e.CopyCount)
	if err != nil {
		return Entry{}, err
	}
	e.Book = b
	e.Status = Status(status.String)
	e.Rating = Rating(rating.Float64)
	e.StartedOn = formatDate(started)
	e.FinishedOn = formatDate(finished)
	return e, nil
}

// entry reads one entry. It returns ErrNotInLibrary if there is none.
func (s *Service) entry(ctx context.Context, q queryer, userID, workID int64) (Entry, error) {
	e, err := scanEntry(q.QueryRowContext(ctx,
		`SELECT `+entryColumns+entryFrom+` WHERE ub.user_id = $1 AND ub.work_id = $2`, userID, workID))
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, ErrNotInLibrary
	}
	if err != nil {
		return Entry{}, fmt.Errorf("library: get entry: %w", err)
	}
	return e, nil
}

// Add puts a book in the user's library with no status, rating, dates or
// notes. It reports whether the entry is new; adding a book that is
// already there changes nothing. It returns ErrBookNotFound if the book
// doesn't exist.
func (s *Service) Add(ctx context.Context, userID, bookID int64) (Entry, bool, error) {
	return s.Update(ctx, userID, bookID, Patch{})
}

// Patch changes some fields of an entry. A nil field is left as it is; a
// pointer to the zero value clears the field (no status, no rating, no
// date, empty notes). The dates are those of the newest reading; if there is
// none, setting one adds a reading.
type Patch struct {
	Status     *Status
	Rating     *Rating
	StartedOn  *string // YYYY-MM-DD
	FinishedOn *string // YYYY-MM-DD
	Notes      *string
}

// Validate checks the fields that are set.
func (p Patch) Validate() error {
	if p.Status != nil && !p.Status.Valid() {
		return &ValidationError{"status", "must be wanted, reading, read or dnf"}
	}
	if p.Rating != nil && !p.Rating.Valid() {
		return &ValidationError{"rating", fmt.Sprintf("must be a number above 0, up to %d", MaxRating)}
	}
	if p.StartedOn != nil {
		if err := validateDate("started_on", *p.StartedOn); err != nil {
			return err
		}
	}
	if p.FinishedOn != nil {
		if err := validateDate("finished_on", *p.FinishedOn); err != nil {
			return err
		}
	}
	if p.Notes != nil {
		if err := validateNotes("notes", *p.Notes); err != nil {
			return err
		}
	}
	return nil
}

// Update applies p to the user's entry for a book, creating the entry
// first if the book isn't in the library yet (the anchor rule). It
// reports whether it created the entry. It returns a *ValidationError for
// a bad value and ErrBookNotFound if the book doesn't exist.
func (s *Service) Update(ctx context.Context, userID, bookID int64, p Patch) (Entry, bool, error) {
	// Joining works can leave notes over the limit. Forms send them along
	// with a new rating or date, so unchanged ones are let through.
	if p.Notes != nil && utf8.RuneCountInString(*p.Notes) > MaxNotes {
		same, err := s.hasNotes(ctx, userID, bookID, *p.Notes)
		if err != nil {
			return Entry{}, false, err
		}
		if same {
			p.Notes = nil
		}
	}
	if err := p.Validate(); err != nil {
		return Entry{}, false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Entry{}, false, fmt.Errorf("library: begin update: %w", err)
	}
	defer tx.Rollback()
	workID, created, err := s.ensureEntry(ctx, tx, userID, bookID)
	if err != nil {
		return Entry{}, false, err
	}
	e, err := s.applyPatch(ctx, tx, userID, workID, p)
	if err != nil {
		return Entry{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return Entry{}, false, fmt.Errorf("library: commit update: %w", err)
	}
	return e, created, nil
}

// hasNotes reports whether the user's entry for a book has these notes.
func (s *Service) hasNotes(ctx context.Context, userID, bookID int64, notes string) (bool, error) {
	workID, err := workOf(ctx, s.db, bookID)
	if err != nil {
		return false, err
	}
	e, err := s.entry(ctx, s.db, userID, workID)
	if errors.Is(err, ErrNotInLibrary) {
		return false, nil
	}
	return err == nil && e.Notes == notes, err
}

// applyPatch writes the set fields of p, already validated, to an entry
// that exists, and returns the result. It reads the entry inside tx, which
// holds the write lock, so another request can't change it in between.
func (s *Service) applyPatch(ctx context.Context, tx *sql.Tx, userID, workID int64, p Patch) (Entry, error) {
	e, err := s.entry(ctx, tx, userID, workID)
	if err != nil {
		return Entry{}, err
	}
	if p.Status != nil {
		e.Status = *p.Status
	}
	if p.Rating != nil {
		e.Rating = *p.Rating
	}
	if p.StartedOn != nil {
		e.StartedOn = *p.StartedOn
	}
	if p.FinishedOn != nil {
		e.FinishedOn = *p.FinishedOn
	}
	if p.Notes != nil {
		e.Notes = *p.Notes
	}
	if err := saveEntry(ctx, tx, userID, workID, e); err != nil {
		return Entry{}, err
	}
	if p.StartedOn == nil && p.FinishedOn == nil {
		return e, nil
	}
	if err := setNewestReading(ctx, tx, userID, workID, ReadingDates{e.StartedOn, e.FinishedOn}); err != nil {
		return Entry{}, err
	}
	// Another reading may be the newest now.
	return s.entry(ctx, tx, userID, workID)
}

// saveEntry writes e to an entry that exists: every field but the dates,
// which belong to its readings.
func saveEntry(ctx context.Context, tx *sql.Tx, userID, workID int64, e Entry) error {
	// No status and no rating are stored as NULL.
	if _, err := tx.ExecContext(ctx,
		`UPDATE user_books SET book_id = $1, status = NULLIF($2, ''), rating = NULLIF($3, 0.0),
		 notes = $4, added_at = $5
		 WHERE user_id = $6 AND work_id = $7`,
		e.Book.ID, e.Status, e.Rating, e.Notes, e.AddedAt.UTC(), userID, workID); err != nil {
		return fmt.Errorf("library: save entry: %w", err)
	}
	return nil
}

// ShowEdition makes the user's entry show this edition: its title, cover
// and year. The user need not own a copy of it. It returns ErrNotInLibrary
// if the book isn't in the library.
func (s *Service) ShowEdition(ctx context.Context, userID, bookID int64) (Entry, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Entry{}, fmt.Errorf("library: begin show edition: %w", err)
	}
	defer tx.Rollback()
	workID, err := workOf(ctx, tx, bookID)
	if errors.Is(err, ErrBookNotFound) {
		return Entry{}, ErrNotInLibrary
	}
	if err != nil {
		return Entry{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE user_books SET book_id = $1 WHERE user_id = $2 AND work_id = $3`, bookID, userID, workID); err != nil {
		return Entry{}, fmt.Errorf("library: show edition: %w", err)
	}
	e, err := s.entry(ctx, tx, userID, workID)
	if err != nil {
		return Entry{}, err
	}
	if err := tx.Commit(); err != nil {
		return Entry{}, fmt.Errorf("library: commit show edition: %w", err)
	}
	return e, nil
}

// Get returns the user's entry for a book with its editions, readings,
// copies, shelves and tags. It returns ErrNotInLibrary if the book isn't in the library
// (including when no such book exists).
func (s *Service) Get(ctx context.Context, userID, bookID int64) (Detail, error) {
	workID, err := workOf(ctx, s.db, bookID)
	if errors.Is(err, ErrBookNotFound) {
		return Detail{}, ErrNotInLibrary
	}
	if err != nil {
		return Detail{}, err
	}
	e, err := s.entry(ctx, s.db, userID, workID)
	if err != nil {
		return Detail{}, err
	}
	d := Detail{Entry: e}
	if d.Editions, err = books.Editions(ctx, s.db, workID); err != nil {
		return Detail{}, err
	}
	if d.Readings, err = readingsOf(ctx, s.db, userID, workID); err != nil {
		return Detail{}, err
	}
	if d.Copies, err = copiesOf(ctx, s.db, userID, workID); err != nil {
		return Detail{}, err
	}
	if d.Shelves, err = s.refs(ctx,
		`SELECT s.id, s.name FROM shelf_books sb JOIN shelves s ON s.id = sb.shelf_id
		 WHERE sb.user_id = $1 AND sb.work_id = $2 ORDER BY s.position, lower(s.name), s.id`,
		userID, workID); err != nil {
		return Detail{}, fmt.Errorf("library: list shelves: %w", err)
	}
	if d.Tags, err = s.refs(ctx,
		`SELECT t.id, t.name FROM book_tags bt JOIN tags t ON t.id = bt.tag_id
		 WHERE bt.user_id = $1 AND bt.work_id = $2 ORDER BY lower(t.name), t.id`,
		userID, workID); err != nil {
		return Detail{}, fmt.Errorf("library: list tags: %w", err)
	}
	return d, nil
}

func (s *Service) refs(ctx context.Context, query string, args ...any) ([]Ref, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Ref{}
	for rows.Next() {
		var r Ref
		if err := rows.Scan(&r.ID, &r.Name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Remove takes a book out of the user's library. It is a hard delete: the
// entry's readings, copies, shelf entries and tags go with it (the foreign
// keys cascade). It returns ErrNotInLibrary if the book isn't there.
func (s *Service) Remove(ctx context.Context, userID, bookID int64) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM user_books WHERE user_id = $1 AND work_id = (SELECT work_id FROM books WHERE id = $2)`,
		userID, bookID)
	if err != nil {
		return fmt.Errorf("library: remove entry: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("library: remove entry: %w", err)
	}
	if n == 0 {
		return ErrNotInLibrary
	}
	return nil
}

// Paging limits for List.
const (
	DefaultLimit = 50
	MaxLimit     = 200
)

// StatusFilterNone is the List status filter for entries with no status.
const StatusFilterNone = "none"

// ListOptions selects a page of the library.
type ListOptions struct {
	// Status keeps only entries with this status: one of Statuses, or
	// StatusFilterNone for entries without one. "" keeps every entry.
	Status string
	// Shelf keeps only entries on the user's shelf with this id; 0 keeps
	// every entry.
	Shelf int64
	// Tag keeps only entries with the user's tag with this id; 0 keeps
	// every entry.
	Tag int64
	// Cursor is the next value from the previous page, or "" for the
	// first page.
	Cursor string
	// Limit is the page size, from 1 to MaxLimit. 0 means DefaultLimit.
	Limit int
}

// List returns one page of the user's library, newest first, and the
// cursor for the next page ("" on the last page). It returns a
// *ValidationError for a bad status or limit, ErrInvalidCursor for a
// cursor it did not make, and ErrShelfNotFound or ErrTagNotFound for a
// filter naming a shelf or tag the user doesn't have.
func (s *Service) List(ctx context.Context, userID int64, opts ListOptions) ([]Entry, string, error) {
	limit := opts.Limit
	if limit == 0 {
		limit = DefaultLimit
	}
	if limit < 1 || limit > MaxLimit {
		return nil, "", &ValidationError{"limit", fmt.Sprintf("must be from 1 to %d", MaxLimit)}
	}

	where := []string{"ub.user_id = $1"}
	args := []any{userID}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	switch st := opts.Status; {
	case st == "":
	case st == StatusFilterNone:
		where = append(where, "ub.status IS NULL")
	case Status(st).Valid():
		where = append(where, "ub.status = "+arg(st))
	default:
		return nil, "", &ValidationError{"status", "must be wanted, reading, read, dnf or none"}
	}
	for _, c := range []CollectionID{{Shelf, opts.Shelf}, {Tag, opts.Tag}} {
		if c.ID == 0 {
			continue
		}
		if err := checkOwned(ctx, s.db, userID, c); err != nil {
			return nil, "", err
		}
		k := kinds[c.Kind]
		where = append(where, "EXISTS (SELECT 1 FROM "+k.links+" l WHERE l."+k.idColumn+" = "+arg(c.ID)+
			" AND l.user_id = ub.user_id AND l.work_id = ub.work_id)")
	}
	if opts.Cursor != "" {
		c, err := decodeCursor(opts.Cursor)
		if err != nil {
			return nil, "", err
		}
		where = append(where, "(ub.added_at, ub.work_id) < ("+arg(c.addedAt)+", "+arg(c.workID)+")")
	}

	query := `SELECT ` + entryColumns + entryFrom +
		` WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY ub.added_at DESC, ub.work_id DESC LIMIT ` + arg(limit+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, "", fmt.Errorf("library: list: %w", err)
	}
	defer rows.Close()
	items := []Entry{}
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, "", fmt.Errorf("library: list: %w", err)
		}
		items = append(items, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("library: list: %w", err)
	}
	next := ""
	if len(items) > limit {
		items = items[:limit]
		last := items[limit-1]
		next = cursor{addedAt: last.AddedAt, workID: last.Book.WorkID}.encode()
	}
	return items, next, nil
}
