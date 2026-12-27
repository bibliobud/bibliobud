package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/bibliobud/bibliobud/internal/books"
)

// Work ids stay inside this package's transactions: the methods here take
// the id of any edition of a work. A join deletes the emptied work, and the
// database can give its id to the next new book, so a request that was sent
// twice, or came from an old page, could otherwise change the wrong book.
// Books are never deleted, so a book's id always means the same edition.

// ErrOwnerOnly means only the server's owner may move this edition.
var ErrOwnerOnly = errors.New("only the owner can move this edition")

// MoveEdition makes a book an edition of the same work as the book sameAs,
// or of a new work of its own if sameAs is 0. Moving it to where it already
// is changes nothing. What happens to people's libraries is described at
// regroup.
//
// The server's owner can move any edition. Anyone else can only move one
// that is alone in its work and in nobody else's library, and otherwise
// gets ErrOwnerOnly. It returns ErrBookNotFound if either book doesn't
// exist.
func (s *Service) MoveEdition(ctx context.Context, userID int64, isOwner bool, bookID, sameAs int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("library: begin move edition: %w", err)
	}
	defer tx.Rollback()
	from, err := workOf(ctx, tx, bookID)
	if err != nil {
		return err
	}
	var toWork int64 // 0 for a new one
	if sameAs != 0 {
		if toWork, err = workOf(ctx, tx, sameAs); err != nil {
			return err
		}
	}
	alone, othersHaveIt, err := editionUse(ctx, tx, userID, from)
	if err != nil {
		return err
	}
	if toWork == from || toWork == 0 && alone {
		return nil
	}
	if !isOwner && (!alone || othersHaveIt) {
		return ErrOwnerOnly
	}
	if toWork == 0 {
		if toWork, err = books.NewWork(ctx, tx, s.now()); err != nil {
			return err
		}
	}
	if err := s.regroup(ctx, tx, []int64{bookID}, from, toWork); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("library: commit move edition: %w", err)
	}
	return nil
}

// JoinWorks moves every edition of the work that bookID belongs to, to the
// work that the book into belongs to, and deletes the emptied work. If they
// are in the same work already, it changes nothing. What happens to
// people's libraries is described at regroup. It returns ErrBookNotFound if
// either book doesn't exist. Only the server's owner may do this; the
// caller checks that.
//
// It returns ErrChanged if the works have other editions than shown says, or
// if more people have both: their entries become one, which can't be undone.
// A nil shown skips this check.
func (s *Service) JoinWorks(ctx context.Context, bookID, into int64, shown *JoinShown) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("library: begin join: %w", err)
	}
	defer tx.Rollback()
	from, err := workWithEditions(ctx, tx, bookID)
	if err != nil {
		return err
	}
	to, err := workWithEditions(ctx, tx, into)
	if err != nil {
		return err
	}
	if from.ID == to.ID {
		return nil
	}
	if shown != nil {
		both, err := haveBoth(ctx, tx, from.ID, to.ID)
		if err != nil {
			return err
		}
		if both > shown.Both || !sameEditions(slices.Concat(from.Editions, to.Editions), shown.Editions) {
			return ErrChanged
		}
	}
	var bookIDs []int64
	for _, b := range from.Editions {
		bookIDs = append(bookIDs, b.ID)
	}
	if err := s.regroup(ctx, tx, bookIDs, from.ID, to.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("library: commit join: %w", err)
	}
	return nil
}

// regroup moves editions from one work to another, with what everyone has
// recorded about them. It is the only code that changes an edition's work.
// A work left without editions is deleted.
//
// For each person with the work in their library:
//
//   - Copies follow their edition.
//   - The details (status, rating, dates, notes), shelves and tags follow
//     the edition their entry shows.
//   - If they then have copies on both sides, the side without the details
//     gets a plain entry.
//   - If they already had an entry for the other work, the two are joined
//     (see joinEntries).
func (s *Service) regroup(ctx context.Context, tx *sql.Tx, bookIDs []int64, from, to int64) error {
	// The entries and copies follow below. Until then they name an edition
	// of another work, which the database only checks at commit.
	for _, id := range bookIDs {
		if err := books.SetWork(ctx, tx, id, to); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT user_id FROM user_books WHERE work_id = $1 ORDER BY user_id`, from)
	if err != nil {
		return fmt.Errorf("library: list readers: %w", err)
	}
	var userIDs []int64
	if err := eachRow(rows, func() error {
		var id int64
		err := rows.Scan(&id)
		userIDs = append(userIDs, id)
		return err
	}); err != nil {
		return fmt.Errorf("library: list readers: %w", err)
	}
	for _, userID := range userIDs {
		if err := s.regroupUser(ctx, tx, userID, bookIDs, from, to); err != nil {
			return err
		}
	}
	left, err := books.Editions(ctx, tx, from)
	if err != nil {
		return err
	}
	if len(left) == 0 {
		return books.DeleteWork(ctx, tx, from)
	}
	return nil
}

// regroupUser does regroup's part for one person who has the work from.
func (s *Service) regroupUser(ctx context.Context, tx *sql.Tx, userID int64, bookIDs []int64, from, to int64) error {
	e, err := s.entry(ctx, tx, userID, from)
	if err != nil {
		return err
	}
	copies, err := copiesOf(ctx, tx, userID, from)
	if err != nil {
		return err
	}
	var moving, staying []Copy
	for _, c := range copies {
		if slices.Contains(bookIDs, c.BookID) {
			moving = append(moving, c)
		} else {
			staying = append(staying, c)
		}
	}
	detailsMove := slices.Contains(bookIDs, e.Book.ID)
	if !detailsMove && len(moving) == 0 {
		return nil
	}

	// The entry has to exist before copies, shelves and tags can move to it.
	target, err := s.entry(ctx, tx, userID, to)
	switch {
	case errors.Is(err, ErrNotInLibrary):
		target = Entry{Book: e.Book, AddedAt: e.AddedAt}
		if !detailsMove {
			target.Book.ID = moving[0].BookID
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO user_books (user_id, work_id, book_id, added_at) VALUES ($1, $2, $3, $4)`,
			userID, to, target.Book.ID, target.AddedAt); err != nil {
			return fmt.Errorf("library: add entry: %w", err)
		}
		if detailsMove {
			target = e
		}
	case err != nil:
		return err
	case detailsMove:
		target = joinEntries(target, e, s.now().UTC().Format(dateLayout))
	}
	for _, c := range moving {
		if _, err := tx.ExecContext(ctx, `UPDATE copies SET work_id = $1 WHERE id = $2`, to, c.ID); err != nil {
			return fmt.Errorf("library: move copy: %w", err)
		}
	}
	if !detailsMove {
		return nil
	}
	if err := saveEntry(ctx, tx, userID, to, target); err != nil {
		return err
	}
	for _, stmt := range []string{
		`INSERT INTO shelf_books (shelf_id, user_id, work_id, added_at)
		 SELECT shelf_id, user_id, $1, added_at FROM shelf_books WHERE user_id = $2 AND work_id = $3
		 ON CONFLICT DO NOTHING`,
		`INSERT INTO book_tags (tag_id, user_id, work_id)
		 SELECT tag_id, user_id, $1 FROM book_tags WHERE user_id = $2 AND work_id = $3
		 ON CONFLICT DO NOTHING`,
	} {
		if _, err := tx.ExecContext(ctx, stmt, to, userID, from); err != nil {
			return fmt.Errorf("library: move shelves and tags: %w", err)
		}
	}
	if len(staying) == 0 {
		// Its shelf entries and tags, copied above, go with it.
		if _, err := tx.ExecContext(ctx, `DELETE FROM user_books WHERE user_id = $1 AND work_id = $2`, userID, from); err != nil {
			return fmt.Errorf("library: delete moved entry: %w", err)
		}
		return nil
	}
	plain := Entry{AddedAt: e.AddedAt}
	plain.Book.ID = staying[0].BookID
	if err := saveEntry(ctx, tx, userID, from, plain); err != nil {
		return err
	}
	for _, table := range []string{"shelf_books", "book_tags"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE user_id = $1 AND work_id = $2`, userID, from); err != nil {
			return fmt.Errorf("library: clear shelves and tags: %w", err)
		}
	}
	return nil
}

// progress orders the statuses by how far along they are.
var progress = []Status{StatusNone, StatusWanted, StatusReading, StatusDNF, StatusRead}

// joinEntries makes one entry of a person's entries for two works that
// become one. The one whose status is further along stays (target if they
// are equal) and its blanks are filled from the other. Values of the other
// that differ are written into the notes, with the date, so nothing the
// person recorded is lost. The notes can pass MaxNotes that way.
func joinEntries(target, moved Entry, today string) Entry {
	keep, other := target, moved
	if slices.Index(progress, moved.Status) > slices.Index(progress, target.Status) {
		keep, other = moved, target
	}
	var lost []string
	if other.Status != StatusNone && other.Status != keep.Status { // keep has one: it is further along
		lost = append(lost, "status "+strings.ToLower(other.Status.Label()))
	}
	switch {
	case keep.Rating == 0:
		keep.Rating = other.Rating
	case other.Rating != 0 && other.Rating != keep.Rating:
		lost = append(lost, fmt.Sprintf("rating %d", other.Rating))
	}
	for _, d := range []struct {
		name string
		keep *string
		date string
	}{{"started", &keep.StartedOn, other.StartedOn}, {"finished", &keep.FinishedOn, other.FinishedOn}} {
		switch {
		case *d.keep == "":
			*d.keep = d.date
		case d.date != "" && d.date != *d.keep:
			lost = append(lost, d.name+" "+d.date)
		}
	}
	keep.Notes = addNotes(keep.Notes, other.Notes)
	if len(lost) > 0 {
		from := other.Book.Title
		if other.Book.ISBN13 != "" {
			from += " (ISBN " + other.Book.ISBN13 + ")"
		}
		keep.Notes = addNotes(keep.Notes, "Joined on "+today+" from "+from+": "+strings.Join(lost, ", ")+".")
	}
	if other.AddedAt.Before(keep.AddedAt) {
		keep.AddedAt = other.AddedAt
	}
	return keep
}

// addNotes puts more after notes, with a blank line between, unless notes
// already has it as paragraphs of its own.
func addNotes(notes, more string) string {
	const gap = "\n\n"
	switch {
	case more == "" || strings.Contains(gap+notes+gap, gap+more+gap):
		return notes
	case notes == "":
		return more
	}
	return notes + gap + more
}
