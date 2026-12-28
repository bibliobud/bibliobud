package library

import (
	"errors"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
)

func TestImport(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	book := insertBook(t, db, "Dune")
	added := time.Date(2020, 5, 1, 12, 0, 0, 0, time.UTC)
	in := ImportEntry{
		Patch:   Patch{Status: ptr(StatusRead), Rating: ptr(Rating(5)), Notes: ptr("great")},
		Reading: ReadingDates{FinishedOn: "2020-06-01"},
		AddedAt: added,
		Shelves: []string{"Favourites", "sci-fi"},
		Tags:    []string{"classic"},
		Copy:    &CopyInput{Format: "paperback"},
	}
	created, err := s.Import(ctx, uid, book, in)
	if err != nil || !created.Created {
		t.Fatalf("first import: created %v, err %v", created, err)
	}
	// Again, with names in another case and a shelf the user made since:
	// nothing new except that link.
	if _, err := s.CreateCollection(ctx, uid, Shelf, "Later", 0); err != nil {
		t.Fatal(err)
	}
	in.Shelves = []string{"FAVOURITES", "Sci-Fi", "later"}
	in.AddedAt = time.Now()
	created, err = s.Import(ctx, uid, book, in)
	if err != nil || created.Created {
		t.Fatalf("second import: created %v, err %v", created, err)
	}
	d, err := s.Get(ctx, uid, book)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != StatusRead || d.Rating != 5 || d.FinishedOn != "2020-06-01" || d.Notes != "great" {
		t.Errorf("entry = %+v", d.Entry)
	}
	if !d.AddedAt.Equal(added) {
		t.Errorf("added_at = %v, want %v (kept from the first import)", d.AddedAt, added)
	}
	if len(d.Copies) != 1 || d.Copies[0].Format != "paperback" {
		t.Errorf("copies = %+v, want one paperback", d.Copies)
	}
	if len(d.Shelves) != 3 || len(d.Tags) != 1 {
		t.Errorf("shelves = %+v, tags = %+v", d.Shelves, d.Tags)
	}
	if n := count(t, db, `SELECT count(*) FROM shelves WHERE user_id = $1`, uid); n != 3 {
		t.Errorf("%d shelves, want 3", n)
	}

	// Unset fields are left alone.
	if _, err := s.Import(ctx, uid, book, ImportEntry{}); err != nil {
		t.Fatal(err)
	}
	if d2, _ := s.Get(ctx, uid, book); d2.Rating != 5 || d2.Notes != "great" {
		t.Errorf("empty import changed the entry: %+v", d2.Entry)
	}
}

func TestImportErrors(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	book := insertBook(t, db, "Dune")
	if _, err := s.Import(ctx, uid, 999, ImportEntry{}); !errors.Is(err, ErrBookNotFound) {
		t.Errorf("unknown book: %v", err)
	}
	for _, in := range []ImportEntry{
		{Patch: Patch{Rating: ptr(Rating(6))}},
		{Shelves: []string{"  "}},
		{Tags: []string{"a\nb"}},
		{Copy: &CopyInput{Format: "scroll"}},
	} {
		var ve *ValidationError
		if _, err := s.Import(ctx, uid, book, in); !errors.As(err, &ve) {
			t.Errorf("Import(%+v) = %v, want a validation error", in, err)
		}
	}
	if n := count(t, db, `SELECT count(*) FROM user_books`); n != 0 {
		t.Errorf("failed imports left %d entries", n)
	}
}

func TestExport(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	a := insertBook(t, db, "A")
	b := insertBook(t, db, "B")
	if _, err := s.Import(ctx, uid, a, ImportEntry{AddedAt: time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC),
		Shelves: []string{"s1"}, Tags: []string{"t1", "t2"}, Copy: &CopyInput{}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Add(ctx, uid, b); err != nil {
		t.Fatal(err)
	}
	// Another user's data stays out.
	u2, _ := authtest.Login(t, db)
	if _, err := s.Import(ctx, u2.ID, a, ImportEntry{Shelves: []string{"theirs"}, Copy: &CopyInput{}}); err != nil {
		t.Fatal(err)
	}

	ex, err := s.Export(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if len(ex.Entries) != 2 || ex.Entries[0].Book.ID != a || ex.Entries[1].Book.ID != b {
		t.Fatalf("entries = %+v, want A then B", ex.Entries)
	}
	ea, eb := ex.Entries[0], ex.Entries[1]
	if len(ea.Copies) != 1 || len(ea.Shelves) != 1 || len(ea.Tags) != 2 || ea.Tags[0].Name != "t1" {
		t.Errorf("A = %+v", ea)
	}
	if eb.Copies == nil || eb.Shelves == nil || eb.Tags == nil || len(eb.Copies)+len(eb.Shelves)+len(eb.Tags) != 0 {
		t.Errorf("B = %+v, want empty non-nil slices", eb)
	}
	if len(ex.Shelves) != 1 || len(ex.Tags) != 2 {
		t.Errorf("shelves %+v, tags %+v", ex.Shelves, ex.Tags)
	}

	u3, _ := authtest.Login(t, db)
	empty, err := s.Export(ctx, u3.ID)
	if err != nil || empty.Entries == nil || len(empty.Entries) != 0 {
		t.Errorf("empty export = %+v, %v", empty, err)
	}
}
