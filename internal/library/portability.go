package library

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// ImportEntry is what an import records about one book in a library.
// Only set fields are written: an import never clears a value, and never
// takes a book off a shelf or removes a tag, so importing the same file
// twice changes nothing the second time.
type ImportEntry struct {
	// Patch holds the entry fields to set. Nil fields are left alone.
	Patch Patch
	// AddedAt is added_at for a new entry; zero means now. An existing
	// entry keeps its own.
	AddedAt time.Time
	// Shelves and Tags name shelves and tags to link, found ignoring case
	// or created.
	Shelves []string
	Tags    []string
	// Copy, if not nil, is added when the user has no copy of the book
	// yet, so re-importing "owned" doesn't add a copy each time.
	Copy *CopyInput
}

// Validate returns the *ValidationError Import would return for in (field
// "shelves" or "tags" for a bad name), or nil. Call it before storing
// anything the entry depends on, such as a new book.
func (in ImportEntry) Validate() error {
	_, _, err := in.normalize()
	return err
}

// normalize validates in and returns its shelf and tag names, normalized.
func (in ImportEntry) normalize() (shelves, tags []string, err error) {
	if err := in.Patch.Validate(); err != nil {
		return nil, nil, err
	}
	if in.Copy != nil {
		if err := in.Copy.Validate(); err != nil {
			return nil, nil, err
		}
	}
	names := func(field string, raw []string) ([]string, error) {
		out := make([]string, 0, len(raw))
		for _, r := range raw {
			n, err := normalizeName(r)
			if err != nil {
				msg := err.Error()
				if ve, ok := err.(*ValidationError); ok {
					msg = ve.Message
				}
				return nil, &ValidationError{field, fmt.Sprintf("%q %s", r, msg)}
			}
			out = append(out, n)
		}
		return out, nil
	}
	if shelves, err = names("shelves", in.Shelves); err != nil {
		return nil, nil, err
	}
	if tags, err = names("tags", in.Tags); err != nil {
		return nil, nil, err
	}
	return shelves, tags, nil
}

// Import applies in to the user's entry for a book in one transaction,
// creating the entry first if needed (the anchor rule). It reports
// whether it created the entry. It returns ErrBookNotFound, or the
// *ValidationError of in.Validate.
func (s *Service) Import(ctx context.Context, userID, bookID int64, in ImportEntry) (bool, error) {
	shelfNames, tagNames, err := in.normalize()
	if err != nil {
		return false, err
	}
	addedAt := in.AddedAt
	if addedAt.IsZero() {
		addedAt = s.now()
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("library: begin import: %w", err)
	}
	defer tx.Rollback()
	created, err := s.ensureEntryAt(ctx, tx, userID, bookID, addedAt)
	if err != nil {
		return false, err
	}
	if _, err := s.applyPatch(ctx, tx, userID, bookID, in.Patch); err != nil {
		return false, err
	}
	for _, l := range []struct {
		k     *kind
		names []string
	}{{shelfKind, shelfNames}, {tagKind, tagNames}} {
		for _, n := range l.names {
			id, err := l.k.findOrCreate(ctx, tx, userID, n)
			if err != nil {
				return false, err
			}
			if err := s.insertLink(ctx, tx, l.k, userID, id, bookID); err != nil {
				return false, err
			}
		}
	}
	if in.Copy != nil {
		var n int
		if err := tx.QueryRowContext(ctx,
			`SELECT count(*) FROM copies WHERE user_id = $1 AND book_id = $2`, userID, bookID).Scan(&n); err != nil {
			return false, fmt.Errorf("library: count copies: %w", err)
		}
		if n == 0 {
			c := in.Copy
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO copies (user_id, book_id, format, condition, signed, acquired_on, notes)
				 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
				userID, bookID, c.Format, c.Condition, c.Signed, nullDate(c.AcquiredOn), c.Notes); err != nil {
				return false, fmt.Errorf("library: add copy: %w", err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("library: commit import: %w", err)
	}
	return created, nil
}

// Export is everything a user has in their library.
type Export struct {
	// Entries is every entry with its copies, shelves and tags, oldest
	// first. The slices are never nil.
	Entries []Detail
	Shelves []Shelf
	Tags    []Tag
}

// Export reads the user's whole library: entries, copies, shelf and tag
// links, shelves and tags. It runs a fixed number of queries, however
// large the library.
func (s *Service) Export(ctx context.Context, userID int64) (Export, error) {
	out := Export{Entries: []Detail{}}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+entryColumns+entryFrom+` WHERE ub.user_id = $1 ORDER BY ub.added_at, ub.book_id`, userID)
	if err != nil {
		return Export{}, fmt.Errorf("library: export entries: %w", err)
	}
	index := map[int64]int{}
	err = eachRow(rows, func() error {
		e, err := scanEntry(rows)
		if err != nil {
			return err
		}
		index[e.Book.ID] = len(out.Entries)
		out.Entries = append(out.Entries, Detail{Entry: e, Copies: []Copy{}, Shelves: []Ref{}, Tags: []Ref{}})
		return nil
	})
	if err != nil {
		return Export{}, fmt.Errorf("library: export entries: %w", err)
	}

	rows, err = s.db.QueryContext(ctx,
		`SELECT `+copyColumns+` FROM copies WHERE user_id = $1 ORDER BY id`, userID)
	if err != nil {
		return Export{}, fmt.Errorf("library: export copies: %w", err)
	}
	err = eachRow(rows, func() error {
		c, err := scanCopy(rows)
		if err != nil {
			return err
		}
		if i, ok := index[c.BookID]; ok {
			out.Entries[i].Copies = append(out.Entries[i].Copies, c)
		}
		return nil
	})
	if err != nil {
		return Export{}, fmt.Errorf("library: export copies: %w", err)
	}

	for _, l := range []struct {
		query string
		add   func(d *Detail, r Ref)
	}{
		{`SELECT sb.book_id, s.id, s.name FROM shelf_books sb JOIN shelves s ON s.id = sb.shelf_id
		  WHERE sb.user_id = $1 ORDER BY s.position, lower(s.name), s.id`,
			func(d *Detail, r Ref) { d.Shelves = append(d.Shelves, r) }},
		{`SELECT bt.book_id, t.id, t.name FROM book_tags bt JOIN tags t ON t.id = bt.tag_id
		  WHERE bt.user_id = $1 ORDER BY lower(t.name), t.id`,
			func(d *Detail, r Ref) { d.Tags = append(d.Tags, r) }},
	} {
		rows, err := s.db.QueryContext(ctx, l.query, userID)
		if err != nil {
			return Export{}, fmt.Errorf("library: export links: %w", err)
		}
		err = eachRow(rows, func() error {
			var bookID int64
			var r Ref
			if err := rows.Scan(&bookID, &r.ID, &r.Name); err != nil {
				return err
			}
			if i, ok := index[bookID]; ok {
				l.add(&out.Entries[i], r)
			}
			return nil
		})
		if err != nil {
			return Export{}, fmt.Errorf("library: export links: %w", err)
		}
	}

	if out.Shelves, err = s.Shelves(ctx, userID); err != nil {
		return Export{}, err
	}
	if out.Tags, err = s.Tags(ctx, userID); err != nil {
		return Export{}, err
	}
	return out, nil
}

// eachRow calls fn for each row of rows, then closes it.
func eachRow(rows *sql.Rows, fn func() error) error {
	defer rows.Close()
	for rows.Next() {
		if err := fn(); err != nil {
			return err
		}
	}
	return rows.Err()
}
