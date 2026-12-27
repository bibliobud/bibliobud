package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const copyColumns = `id, work_id, book_id, format, condition, signed, acquired_on, notes`

func scanCopy(row scanner) (Copy, error) {
	var c Copy
	var acquired sql.NullTime
	if err := row.Scan(&c.ID, &c.WorkID, &c.BookID, &c.Format, &c.Condition, &c.Signed, &acquired, &c.Notes); err != nil {
		return Copy{}, err
	}
	c.AcquiredOn = formatDate(acquired)
	return c, nil
}

// CopyInput is a new copy.
type CopyInput struct {
	Format     string // "" or one of Formats
	Condition  string // "" or one of Conditions
	Signed     bool
	AcquiredOn string // "" or YYYY-MM-DD
	Notes      string
}

// Validate checks every field.
func (in CopyInput) Validate() error {
	return CopyPatch{Format: &in.Format, Condition: &in.Condition, AcquiredOn: &in.AcquiredOn, Notes: &in.Notes}.Validate()
}

// CopyPatch changes some fields of a copy. A nil field is left as it is.
type CopyPatch struct {
	BookID     *int64 // another edition of the same work
	Format     *string
	Condition  *string
	Signed     *bool
	AcquiredOn *string // "" clears the date
	Notes      *string
}

// Validate checks the fields that are set.
func (p CopyPatch) Validate() error {
	if p.Format != nil {
		if err := validateChoice("format", *p.Format, Formats); err != nil {
			return err
		}
	}
	if p.Condition != nil {
		if err := validateChoice("condition", *p.Condition, Conditions); err != nil {
			return err
		}
	}
	if p.AcquiredOn != nil {
		if err := validateDate("acquired_on", *p.AcquiredOn); err != nil {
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

// AddCopy records a copy of a book the user owns. If the book isn't in
// the user's library yet, it is added first (the anchor rule). It returns
// a *ValidationError for a bad value and ErrBookNotFound if the book
// doesn't exist.
func (s *Service) AddCopy(ctx context.Context, userID, bookID int64, in CopyInput) (Copy, error) {
	if err := in.Validate(); err != nil {
		return Copy{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Copy{}, fmt.Errorf("library: begin add copy: %w", err)
	}
	defer tx.Rollback()
	workID, _, err := s.ensureEntry(ctx, tx, userID, bookID)
	if err != nil {
		return Copy{}, err
	}
	c, err := insertCopy(ctx, tx, userID, workID, bookID, in)
	if err != nil {
		return Copy{}, err
	}
	if err := tx.Commit(); err != nil {
		return Copy{}, fmt.Errorf("library: commit add copy: %w", err)
	}
	return c, nil
}

// AddFirstCopy adds a copy without details of the edition bookID, unless the
// user has a copy of it already, so doing it twice adds one. It adds the
// book to the library if it isn't there, reports whether it added a copy, and
// returns ErrBookNotFound if the book doesn't exist.
func (s *Service) AddFirstCopy(ctx context.Context, userID, bookID int64) (added bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("library: begin add first copy: %w", err)
	}
	defer tx.Rollback()
	workID, _, err := s.ensureEntry(ctx, tx, userID, bookID)
	if err != nil {
		return false, err
	}
	if added, err = insertFirstCopy(ctx, tx, userID, workID, bookID, CopyInput{}); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("library: commit add first copy: %w", err)
	}
	return added, nil
}

// insertFirstCopy is insertCopy, but does nothing if the user has a copy of
// this edition. tx holds the write lock, so a second request waits and then
// finds the first one's copy.
func insertFirstCopy(ctx context.Context, tx *sql.Tx, userID, workID, bookID int64, in CopyInput) (added bool, err error) {
	var n int
	if err := tx.QueryRowContext(ctx,
		`SELECT count(*) FROM copies WHERE user_id = $1 AND book_id = $2`, userID, bookID).Scan(&n); err != nil {
		return false, fmt.Errorf("library: count copies: %w", err)
	}
	if n > 0 {
		return false, nil
	}
	_, err = insertCopy(ctx, tx, userID, workID, bookID, in)
	return err == nil, err
}

// insertCopy stores a copy, already validated, of the edition bookID. The
// caller has already ensured the entry for workID, that edition's work.
func insertCopy(ctx context.Context, q queryer, userID, workID, bookID int64, in CopyInput) (Copy, error) {
	c, err := scanCopy(q.QueryRowContext(ctx,
		`INSERT INTO copies (user_id, work_id, book_id, format, condition, signed, acquired_on, notes)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+copyColumns,
		userID, workID, bookID, in.Format, in.Condition, in.Signed, nullDate(in.AcquiredOn), in.Notes))
	if err != nil {
		return Copy{}, fmt.Errorf("library: add copy: %w", err)
	}
	return c, nil
}

// Copy returns one of the user's copies. It returns ErrCopyNotFound if
// the user has no copy with that id.
func (s *Service) Copy(ctx context.Context, userID, copyID int64) (Copy, error) {
	return s.getCopy(ctx, s.db, userID, copyID)
}

// getCopy is Copy reading from q: the database, or a transaction.
func (s *Service) getCopy(ctx context.Context, q queryer, userID, copyID int64) (Copy, error) {
	c, err := scanCopy(q.QueryRowContext(ctx,
		`SELECT `+copyColumns+` FROM copies WHERE id = $1 AND user_id = $2`, copyID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Copy{}, ErrCopyNotFound
	}
	if err != nil {
		return Copy{}, fmt.Errorf("library: get copy: %w", err)
	}
	return c, nil
}

// copiesOf returns the user's copies of a work, in any edition, oldest
// first. It is empty, not nil, when there are none.
func copiesOf(ctx context.Context, q queryer, userID, workID int64) ([]Copy, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT `+copyColumns+` FROM copies WHERE user_id = $1 AND work_id = $2 ORDER BY id`, userID, workID)
	if err != nil {
		return nil, fmt.Errorf("library: list copies: %w", err)
	}
	defer rows.Close()
	out := []Copy{}
	for rows.Next() {
		c, err := scanCopy(rows)
		if err != nil {
			return nil, fmt.Errorf("library: list copies: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("library: list copies: %w", err)
	}
	return out, nil
}

// UpdateCopy applies p to one of the user's copies and returns the
// result. It returns a *ValidationError for a bad value and
// ErrCopyNotFound if the user has no copy with that id.
func (s *Service) UpdateCopy(ctx context.Context, userID, copyID int64, p CopyPatch) (Copy, error) {
	if err := p.Validate(); err != nil {
		return Copy{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Copy{}, fmt.Errorf("library: begin update copy: %w", err)
	}
	defer tx.Rollback()
	// Read inside tx, which holds the write lock, so another request can't
	// change the copy in between.
	c, err := s.getCopy(ctx, tx, userID, copyID)
	if err != nil {
		return Copy{}, err
	}
	if p.BookID != nil {
		work, err := workOf(ctx, tx, *p.BookID)
		if err != nil && !errors.Is(err, ErrBookNotFound) {
			return Copy{}, err
		}
		if work != c.WorkID {
			return Copy{}, &ValidationError{"book_id", "must be an edition of the same book"}
		}
		c.BookID = *p.BookID
	}
	if p.Format != nil {
		c.Format = *p.Format
	}
	if p.Condition != nil {
		c.Condition = *p.Condition
	}
	if p.Signed != nil {
		c.Signed = *p.Signed
	}
	if p.AcquiredOn != nil {
		c.AcquiredOn = *p.AcquiredOn
	}
	if p.Notes != nil {
		c.Notes = *p.Notes
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE copies SET book_id = $1, format = $2, condition = $3, signed = $4, acquired_on = $5, notes = $6
		 WHERE id = $7 AND user_id = $8`,
		c.BookID, c.Format, c.Condition, c.Signed, nullDate(c.AcquiredOn), c.Notes, copyID, userID); err != nil {
		return Copy{}, fmt.Errorf("library: update copy: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Copy{}, fmt.Errorf("library: commit update copy: %w", err)
	}
	return c, nil
}

// DeleteCopy deletes one of the user's copies. The book stays in the
// library. It returns ErrCopyNotFound if the user has no copy with that
// id.
func (s *Service) DeleteCopy(ctx context.Context, userID, copyID int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM copies WHERE id = $1 AND user_id = $2`, copyID, userID)
	if err != nil {
		return fmt.Errorf("library: delete copy: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("library: delete copy: %w", err)
	}
	if n == 0 {
		return ErrCopyNotFound
	}
	return nil
}
