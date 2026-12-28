package library

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/bibliobud/bibliobud/internal/books"
)

// ImportEntry is what an import records about one book in a library.
// Only set fields are written: an import never clears a value, and never
// takes a book off a shelf or removes a tag, so importing the same file
// twice changes nothing the second time.
type ImportEntry struct {
	// Patch holds the entry fields to set, but not the dates: they go in
	// Reading. Nil fields are left alone.
	Patch Patch
	// Reading is a time the user read the book, or empty. See importReading.
	Reading ReadingDates
	// ReadCount is how often the user read this edition, 0 if the file
	// doesn't say. If it is above 1, readings without dates are added until
	// there are that many. If there are that many, Reading adds none.
	ReadCount int
	// AddedAt is added_at for a new entry; zero means now. An existing
	// entry keeps its own.
	AddedAt time.Time
	// Shelves and Tags name shelves and tags to link, found ignoring case
	// or created.
	Shelves []string
	Tags    []string
	// FillOnly keeps what the entry already has: Patch only fills blanks,
	// and its notes are added after the ones there. An import sets it once
	// an earlier row of the file was applied in full to the same work.
	// Import does the same by itself for an edition that the entry doesn't
	// show.
	FillOnly bool
	// Copy, if not nil, is added when the user has no copy of this edition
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
	if err := in.Reading.Validate(); err != nil {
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

// Imported is what Import did.
type Imported struct {
	Created bool // whether the entry is new
	// FilledOnly means that the entry kept what it had and only its blanks
	// were filled: FillOnly was set, or the entry shows another edition.
	FilledOnly bool
	// Kept lists the values that were left out then, because the entry has
	// another, for people to read: "rating 3 (kept 4)".
	Kept []string
	// KeptDate is the same for the dates of Reading, or "": the user has the
	// reading with another date.
	KeptDate string
	// ReplacedRating is the rating the entry had, if in's replaced a
	// different one. The user may have set it by hand.
	ReplacedRating Rating
}

// Import applies in to the user's entry for a book in one transaction,
// creating the entry first if needed (the anchor rule). The values of in
// replace those of the entry only if the entry shows this edition, so that
// importing a file again doesn't undo what joining two works made of them.
// For another edition they only fill blanks, as with FillOnly. It returns
// ErrBookNotFound, or the *ValidationError of in.Validate.
func (s *Service) Import(ctx context.Context, userID, bookID int64, in ImportEntry) (Imported, error) {
	var out Imported
	shelfNames, tagNames, err := in.normalize()
	if err != nil {
		return Imported{}, err
	}
	addedAt := in.AddedAt
	if addedAt.IsZero() {
		addedAt = s.now()
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Imported{}, fmt.Errorf("library: begin import: %w", err)
	}
	defer tx.Rollback()
	var workID int64
	workID, out.Created, err = s.ensureEntryAt(ctx, tx, userID, bookID, addedAt)
	if err != nil {
		return Imported{}, err
	}
	e, err := s.entry(ctx, tx, userID, workID)
	if err != nil {
		return Imported{}, err
	}
	patch := in.Patch
	// An entry that was just created shows this edition.
	out.FilledOnly = in.FillOnly || e.Book.ID != bookID
	if out.FilledOnly {
		patch, out.Kept = patch.fillOnly(e)
	} else {
		if patch.Rating != nil && *patch.Rating != e.Rating {
			out.ReplacedRating = e.Rating
		}
		if patch.Notes != nil && addNotes(e.Notes, *patch.Notes) == e.Notes {
			// Already there, perhaps with more after it: another edition's
			// notes, or the line that joining two works writes.
			patch.Notes = nil
		}
	}
	if _, err := s.applyPatch(ctx, tx, userID, workID, patch); err != nil {
		return Imported{}, err
	}
	count := in.ReadCount
	if out.FilledOnly {
		count = 0 // the readings may be of the edition in another row
	}
	if out.KeptDate, err = importReading(ctx, tx, userID, workID, in.Reading, count); err != nil {
		return Imported{}, err
	}
	if in.ReadCount > 1 { // once says no more than the status does
		if err := addUndated(ctx, tx, userID, workID, in.ReadCount); err != nil {
			return Imported{}, err
		}
	}
	for _, name := range shelfNames {
		if _, err := s.linkNamed(ctx, tx, userID, Shelf, name, workID); err != nil {
			return Imported{}, err
		}
	}
	for _, name := range tagNames {
		if _, err := s.linkNamed(ctx, tx, userID, Tag, name, workID); err != nil {
			return Imported{}, err
		}
	}
	if in.Copy != nil {
		if _, err := insertFirstCopy(ctx, tx, userID, workID, bookID, *in.Copy); err != nil {
			return Imported{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Imported{}, fmt.Errorf("library: commit import: %w", err)
	}
	return out, nil
}

// fillOnly returns the part of p that fills blanks of e, with p's notes
// added after e's, and describes the values it left out.
func (p Patch) fillOnly(e Entry) (fill Patch, kept []string) {
	if p.Status != nil {
		if e.Status == StatusNone {
			fill.Status = p.Status
		} else if *p.Status != e.Status {
			kept = append(kept, leftOut("status", "“"+p.Status.Label()+"”", "“"+e.Status.Label()+"”"))
		}
	}
	if p.Rating != nil {
		if e.Rating == 0 {
			fill.Rating = p.Rating
		} else if *p.Rating != e.Rating {
			kept = append(kept, leftOut("rating", fmt.Sprint(*p.Rating), fmt.Sprint(e.Rating)))
		}
	}
	if p.Notes != nil {
		notes := addNotes(e.Notes, *p.Notes)
		fill.Notes = &notes
	}
	return fill, kept
}

// leftOut describes a value of a file that an import left out, for people to
// read: "rating 3 (kept 4)".
func leftOut(field, given, has string) string {
	return fmt.Sprintf("%s %s (kept %s)", field, given, has)
}

// Export is everything a user has in their library.
type Export struct {
	// Entries is every entry with its editions, readings, copies, shelves
	// and tags, oldest first. The slices are never nil.
	Entries []Detail
	Shelves []Collection
	Tags    []Collection
}

// Export reads the user's whole library: entries, readings, copies, shelf
// and tag links, shelves and tags. It runs a fixed number of queries, however
// large the library, and reads the entries in one transaction, so that an
// edition moved meanwhile can't leave its copies out.
func (s *Service) Export(ctx context.Context, userID int64) (Export, error) {
	out := Export{Entries: []Detail{}}
	// ReadOnly: it doesn't take the write lock.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Export{}, fmt.Errorf("library: begin export: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx,
		`SELECT `+entryColumns+entryFrom+` WHERE ub.user_id = $1 ORDER BY ub.added_at, ub.work_id`, userID)
	if err != nil {
		return Export{}, fmt.Errorf("library: export entries: %w", err)
	}
	index := map[int64]int{} // where each work's entry is in out.Entries
	err = eachRow(rows, func() error {
		e, err := scanEntry(rows)
		if err != nil {
			return err
		}
		index[e.Book.WorkID] = len(out.Entries)
		out.Entries = append(out.Entries, Detail{Entry: e, Editions: []books.Book{}, Readings: []Reading{}, Copies: []Copy{}, Shelves: []Ref{}, Tags: []Ref{}})
		return nil
	})
	if err != nil {
		return Export{}, fmt.Errorf("library: export entries: %w", err)
	}

	rows, err = tx.QueryContext(ctx,
		`SELECT `+books.Columns("b")+` FROM books b JOIN user_books ub ON ub.work_id = b.work_id
		 WHERE ub.user_id = $1 ORDER BY b.id`, userID)
	if err != nil {
		return Export{}, fmt.Errorf("library: export editions: %w", err)
	}
	err = eachRow(rows, func() error {
		b, err := books.Scan(rows)
		if err != nil {
			return err
		}
		if i, ok := index[b.WorkID]; ok {
			out.Entries[i].Editions = append(out.Entries[i].Editions, b)
		}
		return nil
	})
	if err != nil {
		return Export{}, fmt.Errorf("library: export editions: %w", err)
	}

	rows, err = tx.QueryContext(ctx, `SELECT `+readingColumns+` FROM readings WHERE user_id = $1`+newestFirst, userID)
	if err != nil {
		return Export{}, fmt.Errorf("library: export readings: %w", err)
	}
	err = eachRow(rows, func() error {
		r, err := scanReading(rows)
		if err != nil {
			return err
		}
		if i, ok := index[r.WorkID]; ok {
			out.Entries[i].Readings = append(out.Entries[i].Readings, r)
		}
		return nil
	})
	if err != nil {
		return Export{}, fmt.Errorf("library: export readings: %w", err)
	}

	rows, err = tx.QueryContext(ctx,
		`SELECT `+copyColumns+` FROM copies WHERE user_id = $1 ORDER BY id`, userID)
	if err != nil {
		return Export{}, fmt.Errorf("library: export copies: %w", err)
	}
	err = eachRow(rows, func() error {
		c, err := scanCopy(rows)
		if err != nil {
			return err
		}
		if i, ok := index[c.WorkID]; ok {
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
		{`SELECT sb.work_id, s.id, s.name FROM shelf_books sb JOIN shelves s ON s.id = sb.shelf_id
		  WHERE sb.user_id = $1 ORDER BY s.position, lower(s.name), s.id`,
			func(d *Detail, r Ref) { d.Shelves = append(d.Shelves, r) }},
		{`SELECT bt.work_id, t.id, t.name FROM book_tags bt JOIN tags t ON t.id = bt.tag_id
		  WHERE bt.user_id = $1 ORDER BY lower(t.name), t.id`,
			func(d *Detail, r Ref) { d.Tags = append(d.Tags, r) }},
	} {
		rows, err := tx.QueryContext(ctx, l.query, userID)
		if err != nil {
			return Export{}, fmt.Errorf("library: export links: %w", err)
		}
		err = eachRow(rows, func() error {
			var workID int64
			var r Ref
			if err := rows.Scan(&workID, &r.ID, &r.Name); err != nil {
				return err
			}
			if i, ok := index[workID]; ok {
				l.add(&out.Entries[i], r)
			}
			return nil
		})
		if err != nil {
			return Export{}, fmt.Errorf("library: export links: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return Export{}, fmt.Errorf("library: end export: %w", err)
	}

	if out.Shelves, err = s.Collections(ctx, userID, Shelf); err != nil {
		return Export{}, err
	}
	if out.Tags, err = s.Collections(ctx, userID, Tag); err != nil {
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
