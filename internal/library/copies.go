package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const copyColumns = `id, book_id, format, condition, signed, acquired_on, notes`

func scanCopy(row scanner) (Copy, error) {
	var c Copy
	var acquired sql.NullTime
	if err := row.Scan(&c.ID, &c.BookID, &c.Format, &c.Condition, &c.Signed, &acquired, &c.Notes); err != nil {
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
	if _, err := s.ensureEntry(ctx, tx, userID, bookID); err != nil {
		return Copy{}, err
	}
	c, err := scanCopy(tx.QueryRowContext(ctx,
		`INSERT INTO copies (user_id, book_id, format, condition, signed, acquired_on, notes)
		 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING `+copyColumns,
		userID, bookID, in.Format, in.Condition, in.Signed, nullDate(in.AcquiredOn), in.Notes))
	if err != nil {
		return Copy{}, fmt.Errorf("library: add copy: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Copy{}, fmt.Errorf("library: commit add copy: %w", err)
	}
	return c, nil
}

// Copy returns one of the user's copies. It returns ErrCopyNotFound if
// the user has no copy with that id.
func (s *Service) Copy(ctx context.Context, userID, copyID int64) (Copy, error) {
	c, err := scanCopy(s.db.QueryRowContext(ctx,
		`SELECT `+copyColumns+` FROM copies WHERE id = $1 AND user_id = $2`, copyID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Copy{}, ErrCopyNotFound
	}
	if err != nil {
		return Copy{}, fmt.Errorf("library: get copy: %w", err)
	}
	return c, nil
}

// Copies returns the user's copies of a book, oldest first. It is empty,
// not nil, when there are none.
func (s *Service) Copies(ctx context.Context, userID, bookID int64) ([]Copy, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+copyColumns+` FROM copies WHERE user_id = $1 AND book_id = $2 ORDER BY id`, userID, bookID)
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
	var sets []string
	var args []any
	set := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, col+" = $"+strconv.Itoa(len(args)))
	}
	if p.Format != nil {
		set("format", *p.Format)
	}
	if p.Condition != nil {
		set("condition", *p.Condition)
	}
	if p.Signed != nil {
		set("signed", *p.Signed)
	}
	if p.AcquiredOn != nil {
		set("acquired_on", nullDate(*p.AcquiredOn))
	}
	if p.Notes != nil {
		set("notes", *p.Notes)
	}
	if len(sets) == 0 {
		return s.Copy(ctx, userID, copyID)
	}
	n := len(args)
	args = append(args, copyID, userID)
	c, err := scanCopy(s.db.QueryRowContext(ctx,
		`UPDATE copies SET `+strings.Join(sets, ", ")+
			` WHERE id = $`+strconv.Itoa(n+1)+` AND user_id = $`+strconv.Itoa(n+2)+
			` RETURNING `+copyColumns, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return Copy{}, ErrCopyNotFound
	}
	if err != nil {
		return Copy{}, fmt.Errorf("library: update copy: %w", err)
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
