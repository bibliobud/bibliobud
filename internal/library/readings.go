package library

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// A reading is one time that a user read a work. Readings are the history,
// and the entry's status says where the user is now. Neither is worked out
// from the other, so they may disagree.

// ErrReadingNotFound means the user has no reading with the given id.
var ErrReadingNotFound = errors.New("no such reading")

// ReadingDates are the dates of a reading, "" or YYYY-MM-DD. Both can be
// empty: the user read the book, but didn't record when.
type ReadingDates struct {
	StartedOn  string
	FinishedOn string
}

// Reading is one time that a user read a work.
type Reading struct {
	ID     int64
	WorkID int64
	ReadingDates
}

// Validate checks both dates. The finish may come before the start: imported
// data has such readings.
func (d ReadingDates) Validate() error {
	if err := validateDate("started_on", d.StartedOn); err != nil {
		return err
	}
	return validateDate("finished_on", d.FinishedOn)
}

// sharesDate reports whether d and o have a start or a finish date in common.
func (d ReadingDates) sharesDate(o ReadingDates) bool {
	return d.StartedOn != "" && d.StartedOn == o.StartedOn ||
		d.FinishedOn != "" && d.FinishedOn == o.FinishedOn
}

// filledFrom is d with its empty dates taken from o.
func (d ReadingDates) filledFrom(o ReadingDates) ReadingDates {
	return ReadingDates{
		StartedOn:  cmp.Or(d.StartedOn, o.StartedOn),
		FinishedOn: cmp.Or(d.FinishedOn, o.FinishedOn),
	}
}

// sameTime reports whether d and o describe the same reading: they share a
// date, and the other one doesn't differ, though one of them may lack it.
func (d ReadingDates) sameTime(o ReadingDates) bool {
	return d.sharesDate(o) && d.filledFrom(o) == o.filledFrom(d)
}

const readingColumns = `id, work_id, started_on, finished_on`

// newestFirst orders readings: by finish date, or start date if there is
// none, with those without dates last and ties going to the one added last.
const newestFirst = ` ORDER BY COALESCE(finished_on, started_on) DESC NULLS LAST, id DESC`

func scanReading(row scanner) (Reading, error) {
	var r Reading
	var started, finished sql.NullTime
	if err := row.Scan(&r.ID, &r.WorkID, &started, &finished); err != nil {
		return Reading{}, err
	}
	r.StartedOn, r.FinishedOn = formatDate(started), formatDate(finished)
	return r, nil
}

// readingsOf returns the user's readings of a work, newest first. It is
// empty, not nil, when there are none.
func readingsOf(ctx context.Context, q queryer, userID, workID int64) ([]Reading, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT `+readingColumns+` FROM readings WHERE user_id = $1 AND work_id = $2`+newestFirst, userID, workID)
	if err != nil {
		return nil, fmt.Errorf("library: list readings: %w", err)
	}
	out := []Reading{}
	err = eachRow(rows, func() error {
		r, err := scanReading(rows)
		out = append(out, r)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("library: list readings: %w", err)
	}
	return out, nil
}

// AddReading records a time the user read a book. If the book isn't in the
// user's library yet, it is added first (the anchor rule). If a time with the
// same dates is there already, as when a form is sent twice, it returns that
// one. Without dates, it always adds one. It returns a
// *ValidationError for a bad date and ErrBookNotFound if the book doesn't
// exist.
func (s *Service) AddReading(ctx context.Context, userID, bookID int64, d ReadingDates) (Reading, error) {
	if err := d.Validate(); err != nil {
		return Reading{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Reading{}, fmt.Errorf("library: begin add reading: %w", err)
	}
	defer tx.Rollback()
	workID, _, err := s.ensureEntry(ctx, tx, userID, bookID)
	if err != nil {
		return Reading{}, err
	}
	r, err := ensureReading(ctx, tx, userID, workID, d)
	if err != nil {
		return Reading{}, err
	}
	if err := tx.Commit(); err != nil {
		return Reading{}, fmt.Errorf("library: commit add reading: %w", err)
	}
	return r, nil
}

// ensureReading returns the user's reading of a work with exactly these dates,
// and adds it if there is none. Several can have no dates, so it always adds
// one of those.
func ensureReading(ctx context.Context, tx *sql.Tx, userID, workID int64, d ReadingDates) (Reading, error) {
	if d != (ReadingDates{}) {
		readings, err := readingsOf(ctx, tx, userID, workID)
		if err != nil {
			return Reading{}, err
		}
		if i := slices.IndexFunc(readings, func(r Reading) bool { return r.ReadingDates == d }); i >= 0 {
			return readings[i], nil
		}
	}
	return insertReading(ctx, tx, userID, workID, d)
}

// insertReading stores a reading, already validated, of a work that is in
// the user's library.
func insertReading(ctx context.Context, q queryer, userID, workID int64, d ReadingDates) (Reading, error) {
	r, err := scanReading(q.QueryRowContext(ctx,
		`INSERT INTO readings (user_id, work_id, started_on, finished_on) VALUES ($1, $2, $3, $4)
		 RETURNING `+readingColumns,
		userID, workID, nullDate(d.StartedOn), nullDate(d.FinishedOn)))
	if err != nil {
		return Reading{}, fmt.Errorf("library: add reading: %w", err)
	}
	return r, nil
}

// UpdateReading sets both dates of one of the user's readings. It returns a
// *ValidationError for a bad date and ErrReadingNotFound if the user has no
// reading with that id.
func (s *Service) UpdateReading(ctx context.Context, userID, readingID int64, d ReadingDates) (Reading, error) {
	if err := d.Validate(); err != nil {
		return Reading{}, err
	}
	return updateReading(ctx, s.db, userID, readingID, d)
}

func updateReading(ctx context.Context, q queryer, userID, readingID int64, d ReadingDates) (Reading, error) {
	r, err := scanReading(q.QueryRowContext(ctx,
		`UPDATE readings SET started_on = $1, finished_on = $2 WHERE id = $3 AND user_id = $4
		 RETURNING `+readingColumns,
		nullDate(d.StartedOn), nullDate(d.FinishedOn), readingID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Reading{}, ErrReadingNotFound
	}
	if err != nil {
		return Reading{}, fmt.Errorf("library: update reading: %w", err)
	}
	return r, nil
}

// DeleteReading deletes one of the user's readings. The book and its status
// stay as they are. It returns ErrReadingNotFound if the user has no reading
// with that id.
func (s *Service) DeleteReading(ctx context.Context, userID, readingID int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM readings WHERE id = $1 AND user_id = $2`, readingID, userID)
	if err != nil {
		return fmt.Errorf("library: delete reading: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("library: delete reading: %w", err)
	}
	if n == 0 {
		return ErrReadingNotFound
	}
	return nil
}

// patchNewestReading writes the dates of p, already validated, to the user's
// newest reading of a work. If there is none, it adds one, unless p has no
// date.
func patchNewestReading(ctx context.Context, tx *sql.Tx, userID, workID int64, p Patch) error {
	readings, err := readingsOf(ctx, tx, userID, workID)
	if err != nil {
		return err
	}
	var newest Reading // ID 0 if there is none
	if len(readings) > 0 {
		newest = readings[0]
	}
	if p.StartedOn != nil {
		newest.StartedOn = *p.StartedOn
	}
	if p.FinishedOn != nil {
		newest.FinishedOn = *p.FinishedOn
	}
	switch {
	case newest.ID != 0:
		_, err = updateReading(ctx, tx, userID, newest.ID, newest.ReadingDates)
	case newest.ReadingDates != ReadingDates{}:
		_, err = insertReading(ctx, tx, userID, workID, newest.ReadingDates)
	}
	return err
}

// CanReadAgain reports whether to offer someone with this status to start the
// book again: they are done with it, one way or the other.
func (st Status) CanReadAgain() bool { return st == StatusRead || st == StatusDNF }

// ReadAgain starts a book again: its status becomes "reading", and it gets a
// reading that starts today. If the user was done with the book but no reading
// was recorded, one without dates is added first, so that the earlier time still
// counts. If the status is "reading" already, as when the button is pressed
// twice, nothing changes. Any other status will do, because the page that
// offered it can be out of date. An unfinished reading that started today is
// used again: someone went back to another status by mistake. It returns
// ErrNotInLibrary if the book isn't there.
func (s *Service) ReadAgain(ctx context.Context, userID, bookID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("library: begin read again: %w", err)
	}
	defer tx.Rollback()
	workID, err := workOf(ctx, tx, bookID)
	if err != nil {
		return err
	}
	e, err := s.entry(ctx, tx, userID, workID)
	if err != nil || e.Status == StatusReading {
		return err
	}
	if e.Status.CanReadAgain() {
		if err := addUndated(ctx, tx, userID, workID, 1); err != nil {
			return err
		}
	}
	e.Status = StatusReading
	if err := saveEntry(ctx, tx, userID, workID, e); err != nil {
		return err
	}
	today := ReadingDates{StartedOn: s.now().Format(dateLayout)}
	if _, err := ensureReading(ctx, tx, userID, workID, today); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("library: commit read again: %w", err)
	}
	return nil
}

// moveReadings moves the user's readings of one work to another. One that
// describes the same time as a reading already there is joined with it.
func moveReadings(ctx context.Context, tx *sql.Tx, userID, from, to int64) error {
	moving, err := readingsOf(ctx, tx, userID, from)
	if err != nil {
		return err
	}
	there, err := readingsOf(ctx, tx, userID, to)
	if err != nil {
		return err
	}
	for _, m := range moving {
		i := slices.IndexFunc(there, func(r Reading) bool { return r.sameTime(m.ReadingDates) })
		if i < 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE readings SET work_id = $1 WHERE id = $2`, to, m.ID); err != nil {
				return fmt.Errorf("library: move reading: %w", err)
			}
			continue
		}
		if there[i], err = updateReading(ctx, tx, userID, there[i].ID, there[i].filledFrom(m.ReadingDates)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM readings WHERE id = $1`, m.ID); err != nil {
			return fmt.Errorf("library: delete joined reading: %w", err)
		}
	}
	return nil
}

// importReading records a reading from a file. It never changes a date that
// the user has. If the same time is there already, only its blanks are
// filled. If another reading shares one date but differs in the other, that
// one stays, and kept says what was left out. If there is a reading without
// dates, it gets these. If there are as many readings as the file counts, it
// is one whose date the user corrected, and kept says so too; count is 0 if
// the file doesn't say. Otherwise it is a new reading.
func importReading(ctx context.Context, tx *sql.Tx, userID, workID int64, d ReadingDates, count int) (kept string, err error) {
	if d == (ReadingDates{}) {
		return "", nil
	}
	readings, err := readingsOf(ctx, tx, userID, workID)
	if err != nil {
		return "", err
	}
	find := func(match func(ReadingDates) bool) int {
		return slices.IndexFunc(readings, func(r Reading) bool { return match(r.ReadingDates) })
	}
	if find(func(r ReadingDates) bool { return r == d }) >= 0 {
		return "", nil
	}
	same, sharing := find(d.sameTime), find(d.sharesDate)
	undated := find(func(r ReadingDates) bool { return r == ReadingDates{} })
	switch {
	case same >= 0:
		_, err = updateReading(ctx, tx, userID, readings[same].ID, readings[same].filledFrom(d))
	case sharing >= 0:
		return d.keptInstead(readings[sharing].ReadingDates), nil
	case undated >= 0:
		_, err = updateReading(ctx, tx, userID, readings[undated].ID, d)
	case count > 0 && len(readings) >= count:
		// With several, which one was corrected isn't known.
		return d.keptInstead(ReadingDates{}), nil
	default:
		_, err = insertReading(ctx, tx, userID, workID, d)
	}
	return "", err
}

// keptInstead describes the dates of d that were left out because has has
// others, for people to read: "finish date 1 May 2024 (kept 3 May 2024)".
func (d ReadingDates) keptInstead(has ReadingDates) string {
	var out []string
	for _, f := range []struct{ name, given, has string }{
		{"start date", d.StartedOn, has.StartedOn}, {"finish date", d.FinishedOn, has.FinishedOn},
	} {
		switch {
		case f.given == "" || f.given == f.has:
		case f.has == "":
			out = append(out, f.name+" "+dateLabel(f.given))
		default:
			out = append(out, leftOut(f.name, dateLabel(f.given), dateLabel(f.has)))
		}
	}
	return strings.Join(out, ", ")
}

// addUndated adds readings without dates until the user has want readings of
// the work.
func addUndated(ctx context.Context, tx *sql.Tx, userID, workID int64, want int) error {
	readings, err := readingsOf(ctx, tx, userID, workID)
	if err != nil {
		return err
	}
	for range want - len(readings) {
		if _, err := insertReading(ctx, tx, userID, workID, ReadingDates{}); err != nil {
			return err
		}
	}
	return nil
}
