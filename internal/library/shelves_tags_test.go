package library

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
)

func TestShelfCRUD(t *testing.T) {
	s, _, uid := newService(t)
	ctx := t.Context()

	if got, err := s.Collections(ctx, uid, Shelf); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("Shelves = %v, %v; want empty, non-nil", got, err)
	}
	fav, err := s.CreateCollection(ctx, uid, Shelf, "  Favourites ", 0)
	if err != nil || fav.Name != "Favourites" || fav.ID == 0 {
		t.Fatalf("create = %+v, %v", fav, err)
	}
	if _, err := s.CreateCollection(ctx, uid, Shelf, "FAVOURITES", 0); !errors.Is(err, ErrShelfExists) {
		t.Fatalf("duplicate create = %v, want ErrShelfExists", err)
	}
	attic, err := s.CreateCollection(ctx, uid, Shelf, "attic", 0)
	if err != nil {
		t.Fatal(err)
	}
	last, err := s.CreateCollection(ctx, uid, Shelf, "Aardvarks", 5)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Collections(ctx, uid, Shelf)
	if err != nil {
		t.Fatal(err)
	}
	if names := shelfNames(got); names != "attic,Favourites,Aardvarks" {
		t.Fatalf("order = %s", names)
	}

	// Case-only rename of itself is fine; another shelf's name is not.
	if sh, err := s.UpdateCollection(ctx, uid, CollectionID{Shelf, attic.ID}, CollectionPatch{Name: ptr("Attic")}); err != nil || sh.Name != "Attic" {
		t.Fatalf("rename = %+v, %v", sh, err)
	}
	if _, err := s.UpdateCollection(ctx, uid, CollectionID{Shelf, attic.ID}, CollectionPatch{Name: ptr("favourites")}); !errors.Is(err, ErrShelfExists) {
		t.Fatalf("rename to taken = %v, want ErrShelfExists", err)
	}
	if sh, err := s.UpdateCollection(ctx, uid, CollectionID{Shelf, last.ID}, CollectionPatch{Position: ptr(0)}); err != nil || sh.Position != 0 || sh.Name != "Aardvarks" {
		t.Fatalf("move = %+v, %v", sh, err)
	}
	if _, err := s.UpdateCollection(ctx, uid, CollectionID{Shelf, last.ID}, CollectionPatch{Position: ptr(-1)}); !isField(err, "position") {
		t.Fatalf("bad position = %v", err)
	}
	if _, err := s.UpdateCollection(ctx, uid, CollectionID{Shelf, 9999}, CollectionPatch{Name: ptr("x")}); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("update unknown = %v", err)
	}
	if err := s.DeleteCollection(ctx, uid, CollectionID{Shelf, fav.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCollection(ctx, uid, CollectionID{Shelf, fav.ID}); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("second delete = %v", err)
	}
	if ss := must[[]Collection](t)(s.Collections(ctx, uid, Shelf)); shelfNames(ss) != "Aardvarks,Attic" {
		t.Fatalf("shelves after delete = %+v", ss)
	}
}

func shelfNames(ss []Collection) string {
	var out []string
	for _, s := range ss {
		out = append(out, s.Name)
	}
	return strings.Join(out, ",")
}

func isField(err error, field string) bool {
	var verr *ValidationError
	return errors.As(err, &verr) && verr.Field == field
}

func TestNameValidation(t *testing.T) {
	s, _, uid := newService(t)
	for _, name := range []string{"", "   ", strings.Repeat("x", MaxNameLength+1), "a\nb", "a\x00b", "\xff"} {
		if _, err := s.CreateCollection(t.Context(), uid, Shelf, name, 0); !isField(err, "name") {
			t.Errorf("create shelf %q = %v, want name error", name, err)
		}
		if _, err := s.CreateCollection(t.Context(), uid, Tag, name, 0); !isField(err, "name") {
			t.Errorf("create tag %q = %v, want name error", name, err)
		}
	}
	if _, err := s.CreateCollection(t.Context(), uid, Tag, strings.Repeat("é", MaxNameLength), 0); err != nil {
		t.Errorf("100 two-byte characters: %v", err)
	}
}

func TestTagHasNoPosition(t *testing.T) {
	s, _, uid := newService(t)
	if _, err := s.CreateCollection(t.Context(), uid, Tag, "x", 1); !isField(err, "position") {
		t.Errorf("create = %v, want position error", err)
	}
	tag := must[Collection](t)(s.CreateCollection(t.Context(), uid, Tag, "x", 0))
	if _, err := s.UpdateCollection(t.Context(), uid, CollectionID{Tag, tag.ID}, CollectionPatch{Position: ptr(1)}); !isField(err, "position") {
		t.Errorf("update = %v, want position error", err)
	}
}

func TestShelveAnchorsAndCascades(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	bid := insertBook(t, db, "Dune")
	sh, err := s.CreateCollection(ctx, uid, Shelf, "SF", 0)
	if err != nil {
		t.Fatal(err)
	}
	tag, err := s.CreateCollection(ctx, uid, Tag, "classic", 0)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.AddToCollection(ctx, uid, CollectionID{Shelf, sh.ID}, 9999); !errors.Is(err, ErrBookNotFound) {
		t.Fatalf("add unknown book = %v", err)
	}
	if err := s.AddToCollection(ctx, uid, CollectionID{Shelf, 9999}, bid); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("add to unknown shelf = %v", err)
	}
	if n := count(t, db, `SELECT count(*) FROM user_books`); n != 0 {
		t.Fatalf("failed adds anchored %d entries", n)
	}

	// Not in the library yet: shelving adds it.
	for range 2 {
		if err := s.AddToCollection(ctx, uid, CollectionID{Shelf, sh.ID}, bid); err != nil {
			t.Fatal(err)
		}
		if err := s.AddToCollection(ctx, uid, CollectionID{Tag, tag.ID}, bid); err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.Get(ctx, uid, bid)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Shelves) != 1 || d.Shelves[0].Name != "SF" || len(d.Tags) != 1 || d.Tags[0].Name != "classic" {
		t.Fatalf("detail = %+v", d)
	}
	if ss := must[[]Collection](t)(s.Collections(ctx, uid, Shelf)); len(ss) != 1 || ss[0].BookCount != 1 {
		t.Fatalf("shelves = %+v; want one with one book", ss)
	}

	// Removing is idempotent.
	for range 2 {
		if err := s.RemoveFromCollection(ctx, uid, CollectionID{Shelf, sh.ID}, bid); err != nil {
			t.Fatal(err)
		}
		if err := s.RemoveFromCollection(ctx, uid, CollectionID{Tag, tag.ID}, bid); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RemoveFromCollection(ctx, uid, CollectionID{Tag, 9999}, bid); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("remove unknown tag = %v", err)
	}
	if _, err := s.Get(ctx, uid, bid); err != nil {
		t.Fatalf("entry gone after unshelving: %v", err)
	}

	// Deleting a shelf or tag removes only its links.
	if err := s.AddToCollection(ctx, uid, CollectionID{Shelf, sh.ID}, bid); err != nil {
		t.Fatal(err)
	}
	if err := s.AddToCollection(ctx, uid, CollectionID{Tag, tag.ID}, bid); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCollection(ctx, uid, CollectionID{Shelf, sh.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCollection(ctx, uid, CollectionID{Tag, tag.ID}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM shelf_books`) + count(t, db, `SELECT count(*) FROM book_tags`); n != 0 {
		t.Fatalf("%d links left", n)
	}
	if _, err := s.Get(ctx, uid, bid); err != nil {
		t.Fatalf("entry gone after deleting shelf: %v", err)
	}

	// Removing the entry removes its links; the shelf and tag stay.
	sh2 := must[Collection](t)(s.AddToNamedCollection(ctx, uid, Shelf, "keep", bid))
	tag2 := must[Collection](t)(s.AddToNamedCollection(ctx, uid, Tag, "keep", bid))
	if err := s.Remove(ctx, uid, bid); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM shelf_books`) + count(t, db, `SELECT count(*) FROM book_tags`); n != 0 {
		t.Fatalf("%d links left after removing entry", n)
	}
	if ss := must[[]Collection](t)(s.Collections(ctx, uid, Shelf)); len(ss) != 1 || ss[0].ID != sh2.ID {
		t.Fatalf("shelves after removing entry = %+v", ss)
	}
	if ts := must[[]Collection](t)(s.Collections(ctx, uid, Tag)); len(ts) != 1 || ts[0].ID != tag2.ID {
		t.Fatalf("tags after removing entry = %+v", ts)
	}
}

func TestAddNamed(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	bid := insertBook(t, db, "Dune")
	if _, err := s.AddToNamedCollection(ctx, uid, Shelf, "SF", 9999); !errors.Is(err, ErrBookNotFound) {
		t.Fatalf("unknown book = %v", err)
	}
	if n := count(t, db, `SELECT count(*) FROM shelves`); n != 0 {
		t.Fatalf("unknown book created %d shelves", n)
	}
	a, err := s.AddToNamedCollection(ctx, uid, Shelf, " SF ", bid)
	if err != nil || a.Name != "SF" || a.BookCount != 1 {
		t.Fatalf("first = %+v, %v", a, err)
	}
	b, err := s.AddToNamedCollection(ctx, uid, Shelf, "sf", bid)
	if err != nil || b.ID != a.ID || b.Name != "SF" {
		t.Fatalf("second = %+v, %v; want the same shelf", b, err)
	}
	if _, err := s.AddToNamedCollection(ctx, uid, Tag, "", bid); !isField(err, "name") {
		t.Fatalf("blank = %v", err)
	}
	tg, err := s.AddToNamedCollection(ctx, uid, Tag, "Re-read", bid)
	if err != nil || tg.BookCount != 1 {
		t.Fatalf("tag = %+v, %v", tg, err)
	}
}

func TestCrossUser(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	other, _ := authtest.Login(t, db)
	bid := insertBook(t, db, "Dune")
	sh := must[Collection](t)(s.CreateCollection(ctx, uid, Shelf, "Mine", 0))
	tag := must[Collection](t)(s.CreateCollection(ctx, uid, Tag, "mine", 0))

	// Same names are fine for another user.
	if _, err := s.CreateCollection(ctx, other.ID, Shelf, "Mine", 0); err != nil {
		t.Fatal(err)
	}
	if ss := must[[]Collection](t)(s.Collections(ctx, other.ID, Shelf)); len(ss) != 1 || ss[0].ID == sh.ID {
		t.Fatalf("other's shelves = %+v; want only their own", ss)
	}
	if err := s.AddToCollection(ctx, other.ID, CollectionID{Shelf, sh.ID}, bid); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("other's add to shelf = %v", err)
	}
	if err := s.AddToCollection(ctx, other.ID, CollectionID{Tag, tag.ID}, bid); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("other's add tag = %v", err)
	}
	if _, err := s.UpdateCollection(ctx, other.ID, CollectionID{Tag, tag.ID}, CollectionPatch{Name: ptr("x")}); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("other's rename tag = %v", err)
	}
	if err := s.DeleteCollection(ctx, other.ID, CollectionID{Shelf, sh.ID}); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("other's delete shelf = %v", err)
	}
	if err := s.RemoveFromCollection(ctx, other.ID, CollectionID{Shelf, sh.ID}, bid); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("other's remove from shelf = %v", err)
	}
	if _, _, err := s.List(ctx, other.ID, ListOptions{Shelf: sh.ID}); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("other's List by shelf = %v", err)
	}
	// The schema itself refuses a link to another user's shelf.
	if _, _, err := s.Add(ctx, other.ID, bid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO shelf_books (shelf_id, user_id, work_id, added_at) VALUES ($1, $2, (SELECT work_id FROM books WHERE id = $3), CURRENT_TIMESTAMP)`,
		sh.ID, other.ID, bid); err == nil {
		t.Fatal("cross-user shelf_books row was accepted")
	}
}

func TestListShelfTagFilters(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	sh := must[Collection](t)(s.CreateCollection(ctx, uid, Shelf, "SF", 0))
	tag := must[Collection](t)(s.CreateCollection(ctx, uid, Tag, "fav", 0))
	var ids []int64
	for i := range 6 {
		bid := insertBook(t, db, "Book "+string(rune('A'+i)))
		ids = append(ids, bid)
		if _, _, err := s.Add(ctx, uid, bid); err != nil {
			t.Fatal(err)
		}
	}
	// Books 0–3 on the shelf; 1–4 tagged; 2 and 3 read.
	for _, i := range []int{0, 1, 2, 3} {
		if err := s.AddToCollection(ctx, uid, CollectionID{Shelf, sh.ID}, ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	for _, i := range []int{1, 2, 3, 4} {
		if err := s.AddToCollection(ctx, uid, CollectionID{Tag, tag.ID}, ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	read := StatusRead
	for _, i := range []int{2, 3} {
		if _, _, err := s.Update(ctx, uid, ids[i], Patch{Status: &read}); err != nil {
			t.Fatal(err)
		}
	}

	all := func(opts ListOptions) []int64 {
		t.Helper()
		var got []int64
		opts.Limit = 1
		for {
			items, next, err := s.List(ctx, uid, opts)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range items {
				got = append(got, e.Book.ID)
			}
			if next == "" {
				return got
			}
			opts.Cursor = next
		}
	}
	want := func(is ...int) []int64 {
		var out []int64
		for k := len(is) - 1; k >= 0; k-- { // newest first
			out = append(out, ids[is[k]])
		}
		return out
	}
	for _, tc := range []struct {
		name string
		opts ListOptions
		want []int64
	}{
		{"shelf", ListOptions{Shelf: sh.ID}, want(0, 1, 2, 3)},
		{"tag", ListOptions{Tag: tag.ID}, want(1, 2, 3, 4)},
		{"shelf+tag", ListOptions{Shelf: sh.ID, Tag: tag.ID}, want(1, 2, 3)},
		{"shelf+tag+status", ListOptions{Shelf: sh.ID, Tag: tag.ID, Status: "read"}, want(2, 3)},
		{"shelf+none", ListOptions{Shelf: sh.ID, Status: StatusFilterNone}, want(0, 1)},
	} {
		if got := all(tc.opts); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
	if _, _, err := s.List(ctx, uid, ListOptions{Tag: 9999}); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("unknown tag = %v", err)
	}
}

// must returns a function that fails t on a non-nil error and returns v.
func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}
