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

	if got, err := s.Shelves(ctx, uid); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("Shelves = %v, %v; want empty, non-nil", got, err)
	}
	fav, err := s.CreateShelf(ctx, uid, ShelfInput{Name: "  Favourites "})
	if err != nil || fav.Name != "Favourites" || fav.ID == 0 {
		t.Fatalf("CreateShelf = %+v, %v", fav, err)
	}
	if _, err := s.CreateShelf(ctx, uid, ShelfInput{Name: "FAVOURITES"}); !errors.Is(err, ErrShelfExists) {
		t.Fatalf("duplicate CreateShelf = %v, want ErrShelfExists", err)
	}
	attic, err := s.CreateShelf(ctx, uid, ShelfInput{Name: "attic", Position: 0})
	if err != nil {
		t.Fatal(err)
	}
	last, err := s.CreateShelf(ctx, uid, ShelfInput{Name: "Aardvarks", Position: 5})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Shelves(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if names := shelfNames(got); names != "attic,Favourites,Aardvarks" {
		t.Fatalf("order = %s", names)
	}

	// Case-only rename of itself is fine; another shelf's name is not.
	if sh, err := s.UpdateShelf(ctx, uid, attic.ID, ShelfPatch{Name: ptr("Attic")}); err != nil || sh.Name != "Attic" {
		t.Fatalf("rename = %+v, %v", sh, err)
	}
	if _, err := s.UpdateShelf(ctx, uid, attic.ID, ShelfPatch{Name: ptr("favourites")}); !errors.Is(err, ErrShelfExists) {
		t.Fatalf("rename to taken = %v, want ErrShelfExists", err)
	}
	if sh, err := s.UpdateShelf(ctx, uid, last.ID, ShelfPatch{Position: ptr(0)}); err != nil || sh.Position != 0 || sh.Name != "Aardvarks" {
		t.Fatalf("move = %+v, %v", sh, err)
	}
	if _, err := s.UpdateShelf(ctx, uid, last.ID, ShelfPatch{Position: ptr(-1)}); !isField(err, "position") {
		t.Fatalf("bad position = %v", err)
	}
	if _, err := s.UpdateShelf(ctx, uid, 9999, ShelfPatch{Name: ptr("x")}); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("update unknown = %v", err)
	}
	if err := s.DeleteShelf(ctx, uid, fav.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteShelf(ctx, uid, fav.ID); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("second delete = %v", err)
	}
	if ss := must[[]Shelf](t)(s.Shelves(ctx, uid)); shelfNames(ss) != "Aardvarks,Attic" {
		t.Fatalf("shelves after delete = %+v", ss)
	}
}

func shelfNames(ss []Shelf) string {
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
		if _, err := s.CreateShelf(t.Context(), uid, ShelfInput{Name: name}); !isField(err, "name") {
			t.Errorf("CreateShelf(%q) = %v, want name error", name, err)
		}
		if _, err := s.CreateTag(t.Context(), uid, name); !isField(err, "name") {
			t.Errorf("CreateTag(%q) = %v, want name error", name, err)
		}
	}
	if _, err := s.CreateTag(t.Context(), uid, strings.Repeat("é", MaxNameLength)); err != nil {
		t.Errorf("100 two-byte characters: %v", err)
	}
}

func TestShelveAnchorsAndCascades(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	bid := insertBook(t, db, "Dune")
	sh, err := s.CreateShelf(ctx, uid, ShelfInput{Name: "SF"})
	if err != nil {
		t.Fatal(err)
	}
	tag, err := s.CreateTag(ctx, uid, "classic")
	if err != nil {
		t.Fatal(err)
	}

	if err := s.AddToShelf(ctx, uid, sh.ID, 9999); !errors.Is(err, ErrBookNotFound) {
		t.Fatalf("AddToShelf unknown book = %v", err)
	}
	if err := s.AddToShelf(ctx, uid, 9999, bid); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("AddToShelf unknown shelf = %v", err)
	}
	if n := count(t, db, `SELECT count(*) FROM user_books`); n != 0 {
		t.Fatalf("failed adds anchored %d entries", n)
	}

	// Not in the library yet: shelving adds it.
	for range 2 {
		if err := s.AddToShelf(ctx, uid, sh.ID, bid); err != nil {
			t.Fatal(err)
		}
		if err := s.TagBook(ctx, uid, bid, tag.ID); err != nil {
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
	if ss := must[[]Shelf](t)(s.Shelves(ctx, uid)); len(ss) != 1 || ss[0].BookCount != 1 {
		t.Fatalf("shelves = %+v; want one with one book", ss)
	}

	// Removing is idempotent.
	for range 2 {
		if err := s.RemoveFromShelf(ctx, uid, sh.ID, bid); err != nil {
			t.Fatal(err)
		}
		if err := s.UntagBook(ctx, uid, bid, tag.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UntagBook(ctx, uid, bid, 9999); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("UntagBook unknown tag = %v", err)
	}
	if _, err := s.Get(ctx, uid, bid); err != nil {
		t.Fatalf("entry gone after unshelving: %v", err)
	}

	// Deleting a shelf or tag removes only its links.
	if err := s.AddToShelf(ctx, uid, sh.ID, bid); err != nil {
		t.Fatal(err)
	}
	if err := s.TagBook(ctx, uid, bid, tag.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteShelf(ctx, uid, sh.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTag(ctx, uid, tag.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM shelf_books`) + count(t, db, `SELECT count(*) FROM book_tags`); n != 0 {
		t.Fatalf("%d links left", n)
	}
	if _, err := s.Get(ctx, uid, bid); err != nil {
		t.Fatalf("entry gone after deleting shelf: %v", err)
	}

	// Removing the entry removes its links; the shelf and tag stay.
	sh2 := must[Shelf](t)(s.AddToShelfNamed(ctx, uid, bid, "keep"))
	tag2 := must[Tag](t)(s.TagBookNamed(ctx, uid, bid, "keep"))
	if err := s.Remove(ctx, uid, bid); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM shelf_books`) + count(t, db, `SELECT count(*) FROM book_tags`); n != 0 {
		t.Fatalf("%d links left after removing entry", n)
	}
	if ss := must[[]Shelf](t)(s.Shelves(ctx, uid)); len(ss) != 1 || ss[0].ID != sh2.ID {
		t.Fatalf("shelves after removing entry = %+v", ss)
	}
	if ts := must[[]Tag](t)(s.Tags(ctx, uid)); len(ts) != 1 || ts[0].ID != tag2.ID {
		t.Fatalf("tags after removing entry = %+v", ts)
	}
}

func TestAddNamed(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	bid := insertBook(t, db, "Dune")
	if _, err := s.AddToShelfNamed(ctx, uid, 9999, "SF"); !errors.Is(err, ErrBookNotFound) {
		t.Fatalf("unknown book = %v", err)
	}
	if n := count(t, db, `SELECT count(*) FROM shelves`); n != 0 {
		t.Fatalf("unknown book created %d shelves", n)
	}
	a, err := s.AddToShelfNamed(ctx, uid, bid, " SF ")
	if err != nil || a.Name != "SF" || a.BookCount != 1 {
		t.Fatalf("first = %+v, %v", a, err)
	}
	b, err := s.AddToShelfNamed(ctx, uid, bid, "sf")
	if err != nil || b.ID != a.ID || b.Name != "SF" {
		t.Fatalf("second = %+v, %v; want the same shelf", b, err)
	}
	if _, err := s.TagBookNamed(ctx, uid, bid, ""); !isField(err, "name") {
		t.Fatalf("blank = %v", err)
	}
	tg, err := s.TagBookNamed(ctx, uid, bid, "Re-read")
	if err != nil || tg.BookCount != 1 {
		t.Fatalf("tag = %+v, %v", tg, err)
	}
}

func TestCrossUser(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	other, _ := authtest.Login(t, db)
	bid := insertBook(t, db, "Dune")
	sh := must[Shelf](t)(s.CreateShelf(ctx, uid, ShelfInput{Name: "Mine"}))
	tag := must[Tag](t)(s.CreateTag(ctx, uid, "mine"))

	// Same names are fine for another user.
	if _, err := s.CreateShelf(ctx, other.ID, ShelfInput{Name: "Mine"}); err != nil {
		t.Fatal(err)
	}
	if ss := must[[]Shelf](t)(s.Shelves(ctx, other.ID)); len(ss) != 1 || ss[0].ID == sh.ID {
		t.Fatalf("other's shelves = %+v; want only their own", ss)
	}
	if err := s.AddToShelf(ctx, other.ID, sh.ID, bid); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("other's AddToShelf = %v", err)
	}
	if err := s.TagBook(ctx, other.ID, bid, tag.ID); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("other's TagBook = %v", err)
	}
	if _, err := s.RenameTag(ctx, other.ID, tag.ID, "x"); !errors.Is(err, ErrTagNotFound) {
		t.Fatalf("other's RenameTag = %v", err)
	}
	if err := s.DeleteShelf(ctx, other.ID, sh.ID); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("other's DeleteShelf = %v", err)
	}
	if err := s.RemoveFromShelf(ctx, other.ID, sh.ID, bid); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("other's RemoveFromShelf = %v", err)
	}
	if _, _, err := s.List(ctx, other.ID, ListOptions{Shelf: sh.ID}); !errors.Is(err, ErrShelfNotFound) {
		t.Fatalf("other's List by shelf = %v", err)
	}
	// The schema itself refuses a link to another user's shelf.
	if _, _, err := s.Add(ctx, other.ID, bid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO shelf_books (shelf_id, user_id, book_id, added_at) VALUES ($1, $2, $3, CURRENT_TIMESTAMP)`,
		sh.ID, other.ID, bid); err == nil {
		t.Fatal("cross-user shelf_books row was accepted")
	}
}

func TestListShelfTagFilters(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	sh := must[Shelf](t)(s.CreateShelf(ctx, uid, ShelfInput{Name: "SF"}))
	tag := must[Tag](t)(s.CreateTag(ctx, uid, "fav"))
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
		if err := s.AddToShelf(ctx, uid, sh.ID, ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	for _, i := range []int{1, 2, 3, 4} {
		if err := s.TagBook(ctx, uid, ids[i], tag.ID); err != nil {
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
