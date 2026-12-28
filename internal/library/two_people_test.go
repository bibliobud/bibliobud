package library

import (
	"database/sql"
	"reflect"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
)

// twoReaders gives two people the same book. Each has an entry that shows
// another edition of it (hard for me, paper for them), a copy, and a shelf
// and a tag of their own besides a shelf and a tag that both call "all".
// See theirsUnchanged.
func twoReaders(t *testing.T) (s *Service, db *sql.DB, me, they, hard, paper int64) {
	t.Helper()
	s, db, me = newRegroupService(t)
	other, _ := authtest.Login(t, db)
	they = other.ID
	hard = insertBook(t, db, "Dune")
	paper = addEdition(t, db, hard, "Dune (paperback)")
	give := func(uid, bookID int64, name string, status Status, rating Rating) {
		t.Helper()
		must[Imported](t)(s.Import(t.Context(), uid, bookID, ImportEntry{
			Patch:   Patch{Status: &status, Rating: &rating, Notes: &name},
			Shelves: []string{"all", name}, Tags: []string{"all", name}, Copy: &CopyInput{Notes: name},
		}))
	}
	give(me, hard, "mine", StatusRead, 4)
	give(they, paper, "theirs", StatusReading, 2)
	return s, db, me, they, hard, paper
}

// theirsUnchanged remembers everything a person has. Call what it returns
// after someone else did something: the test fails if that changed any of it.
func theirsUnchanged(t *testing.T, s *Service, they int64) func(what string) {
	t.Helper()
	before := must[Export](t)(s.Export(t.Context(), they))
	return func(what string) {
		t.Helper()
		if got := must[Export](t)(s.Export(t.Context(), they)); !reflect.DeepEqual(got, before) {
			t.Fatalf("%s changed what someone else has:\n got %+v\nwant %+v", what, got, before)
		}
	}
}

// Nothing I do to a book changes what someone else has recorded about it, or
// puts that in my export.
func TestTwoPeopleOneBook(t *testing.T) {
	s, db, me, they, hard, paper := twoReaders(t)
	ctx := t.Context()
	third := addEdition(t, db, hard, "Dune (e-book)")
	unchanged := theirsUnchanged(t, s, they)

	mine := must[Detail](t)(s.Get(ctx, me, hard))
	theirs := must[Detail](t)(s.Get(ctx, they, hard))
	if mine.Book.ID != hard || theirs.Book.ID != paper {
		t.Fatalf("shown editions = %d and %d, want %d and %d", mine.Book.ID, theirs.Book.ID, hard, paper)
	}
	for who, want := range map[int64]Detail{me: mine, they: theirs} {
		ex := must[Export](t)(s.Export(ctx, who))
		if len(ex.Entries) != 1 || !reflect.DeepEqual(ex.Entries[0], want) {
			t.Errorf("export of user %d:\n got %+v\nwant only %+v", who, ex.Entries, want)
		}
		if len(ex.Shelves) != 2 || len(ex.Tags) != 2 {
			t.Errorf("export of user %d has shelves %+v and tags %+v, want two of each", who, ex.Shelves, ex.Tags)
		}
	}

	if e := must[Entry](t)(s.ShowEdition(ctx, me, third)); e.Book.ID != third {
		t.Errorf("my entry shows %d, want %d", e.Book.ID, third)
	}
	unchanged("choosing another edition")

	// A name that only someone else uses is free.
	for kind, refs := range map[CollectionKind][]Ref{Shelf: mine.Shelves, Tag: mine.Tags} {
		for _, r := range refs {
			if r.Name != "mine" {
				continue
			}
			c := CollectionID{kind, r.ID}
			if got, err := s.UpdateCollection(ctx, me, c, CollectionPatch{Name: ptr("theirs")}); err != nil || got.Name != "theirs" {
				t.Errorf("rename %+v = %+v, %v; want someone else's name to be free", c, got, err)
			}
		}
	}
	unchanged("renaming a shelf and a tag")

	if err := s.Remove(ctx, me, hard); err != nil {
		t.Fatal(err)
	}
	wantEntry(t, s, me, hard, "none")
	unchanged("removing the book")
}
