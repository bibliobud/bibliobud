package library

import (
	"database/sql"
	"slices"
	"testing"
	"time"
)

// addEdition stores another edition of the work that bookID belongs to.
func addEdition(t *testing.T, db *sql.DB, bookID int64, title string) int64 {
	t.Helper()
	id := insertBook(t, db, title)
	if _, err := db.ExecContext(t.Context(),
		`UPDATE books SET work_id = (SELECT work_id FROM books WHERE id = $1) WHERE id = $2`, bookID, id); err != nil {
		t.Fatal(err)
	}
	return id
}

// Every method takes any edition of a work and finds the one entry.
func TestEditionsShareOneEntry(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	hardback := insertBook(t, db, "Dune (hardback)")
	paperback := addEdition(t, db, hardback, "Dune (paperback)")
	other := insertBook(t, db, "Emma")
	if _, _, err := s.Add(ctx, uid, other); err != nil {
		t.Fatal(err)
	}

	if _, created, err := s.Update(ctx, uid, hardback, Patch{Status: ptr(StatusReading)}); err != nil || !created {
		t.Fatalf("add by hardback: created %v, %v", created, err)
	}
	e, created, err := s.Update(ctx, uid, paperback, Patch{Rating: ptr(Rating(4))})
	if err != nil || created {
		t.Fatalf("update by paperback: created %v, %v; want the same entry", created, err)
	}
	if e.Book.ID != hardback || e.Status != StatusReading || e.Rating != 4 {
		t.Fatalf("entry = %+v; want it to keep showing the hardback", e)
	}

	// Each copy keeps its own edition; an import adds one per edition.
	if _, err := s.AddCopy(ctx, uid, hardback, CopyInput{}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := s.Import(ctx, uid, paperback, ImportEntry{Copy: &CopyInput{}}); err != nil {
			t.Fatal(err)
		}
	}
	shelf := must[Collection](t)(s.AddToNamedCollection(ctx, uid, Shelf, "SF", hardback))
	if err := s.AddToCollection(ctx, uid, CollectionID{Shelf, shelf.ID}, paperback); err != nil {
		t.Fatal(err)
	}
	for _, bookID := range []int64{hardback, paperback} {
		d, err := s.Get(ctx, uid, bookID)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Copies) != 2 || d.Copies[0].BookID != hardback || d.Copies[1].BookID != paperback || d.CopyCount != 2 {
			t.Errorf("by book %d: copies = %+v, count %d", bookID, d.Copies, d.CopyCount)
		}
		if len(d.Shelves) != 1 {
			t.Errorf("by book %d: shelves = %+v, want one", bookID, d.Shelves)
		}
	}

	items, _, err := s.List(ctx, uid, ListOptions{Shelf: shelf.ID})
	if err != nil || !slices.Equal(bookIDs(items), []int64{hardback}) {
		t.Errorf("shelf lists %v, %v; want one entry", bookIDs(items), err)
	}
	ex, err := s.Export(ctx, uid)
	if err != nil || len(ex.Entries) != 2 || len(ex.Entries[1].Copies) != 2 || len(ex.Entries[1].Shelves) != 1 {
		t.Errorf("export = %+v, %v", ex.Entries, err)
	}

	// Taking either edition off the shelf, or out of the library, does it
	// for the work.
	if err := s.RemoveFromCollection(ctx, uid, CollectionID{Shelf, shelf.ID}, paperback); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM shelf_books`); n != 0 {
		t.Errorf("%d shelf entries left", n)
	}
	if err := s.Remove(ctx, uid, paperback); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM user_books`) + count(t, db, `SELECT count(*) FROM copies`); n != 1 {
		t.Errorf("%d entries and copies left, want only the other book's entry", n)
	}
}

// Entries added at the same moment are paged by work id, whichever
// edition they show.
func TestListPagesByWork(t *testing.T) {
	s, db, uid := newService(t)
	s.now = func() time.Time { return time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC) }
	first, second, third := insertBook(t, db, "A"), insertBook(t, db, "B"), insertBook(t, db, "C")
	// The first work's entry shows an edition stored last.
	late := addEdition(t, db, first, "A again")
	for _, id := range []int64{late, second, third} {
		if _, _, err := s.Add(t.Context(), uid, id); err != nil {
			t.Fatal(err)
		}
	}
	var got []int64
	opts := ListOptions{Limit: 1}
	for range 4 {
		items, next, err := s.List(t.Context(), uid, opts)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, bookIDs(items)...)
		if opts.Cursor = next; next == "" {
			break
		}
	}
	if want := []int64{third, second, late}; !slices.Equal(got, want) {
		t.Errorf("paged ids = %v, want %v", got, want)
	}
}
