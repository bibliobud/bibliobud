package library

import (
	"database/sql"
	"errors"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/books"
)

func ids(ws ...books.Work) []int64 {
	out := []int64{}
	for _, w := range ws {
		for _, b := range w.Editions {
			out = append(out, b.ID)
		}
	}
	return out
}

func countEntries(t *testing.T, db *sql.DB) (n int) {
	t.Helper()
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM user_books`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The numbers on the confirmation pages are what then happens: a join
// leaves one entry less for each person in Both, and separating adds one for
// each in Split. Random libraries of three editions are joined and
// separated.
func TestPreviewsAreTrue(t *testing.T) {
	s, db, _ := newRegroupService(t)
	ctx := t.Context()
	rnd := rand.New(rand.NewPCG(1, 2))
	var users []int64
	for range 4 {
		u, _ := authtest.Login(t, db)
		users = append(users, u.ID)
	}
	splits, boths, unequal := 0, 0, 0
	for range 25 {
		a, b := insertBook(t, db, "A"), insertBook(t, db, "B")
		a2 := addEdition(t, db, a, "A2")
		for _, uid := range users {
			for _, id := range []int64{a, a2, b} {
				switch rnd.IntN(4) {
				case 0:
					mustAdd(t, s, uid, id)
				case 1:
					if _, err := s.AddCopy(ctx, uid, id, CopyInput{}); err != nil {
						t.Fatal(err)
					}
				case 2:
					if _, err := s.ShowEdition(ctx, uid, id); err != nil && !errors.Is(err, ErrNotInLibrary) {
						t.Fatal(err)
					}
				}
			}
		}
		j, err := s.PreviewJoin(ctx, a, b)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			book int64
			have int
		}{{a, j.HaveFrom}, {b, j.HaveInto}} {
			var n int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM user_books WHERE work_id = (SELECT work_id FROM books WHERE id = $1)`, c.book).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != c.have {
				t.Errorf("join: %d people have book %d, the preview says %d", n, c.book, c.have)
			}
		}
		if j.HaveFrom != j.HaveInto {
			unequal++
		}
		before := countEntries(t, db)
		if err := s.JoinWorks(ctx, a, b, &JoinShown{Editions: ids(j.From, j.Into), Both: j.Both}); err != nil {
			t.Fatal(err)
		}
		if got := before - countEntries(t, db); got != j.Both {
			t.Errorf("join: %d entries less, Both = %d", got, j.Both)
		}
		p, err := s.PreviewSeparate(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		before = countEntries(t, db)
		if err := s.SeparateEdition(ctx, a, ids(p.Work)); err != nil {
			t.Fatal(err)
		}
		if got := countEntries(t, db) - before; got != p.Split {
			t.Errorf("separate: %d entries more, Split = %d", got, p.Split)
		}
		after, err := s.PreviewSeparate(ctx, a)
		if err != nil || after.Have != p.Have || after.Split != 0 || len(after.Work.Editions) != 1 {
			t.Errorf("after separating: %+v, %v; %d people had it before", after, err, p.Have)
		}
		splits, boths = splits+p.Split, boths+j.Both
	}
	if splits == 0 || boths == 0 || unequal == 0 {
		t.Errorf("nothing tested: %d splits, %d joined entries, %d joins with unequal numbers", splits, boths, unequal)
	}
}

// A form from a page that is out of date is refused, and one sent twice
// changes nothing more.
func TestEditionsChanged(t *testing.T) {
	s, db, _ := newRegroupService(t)
	ctx := t.Context()
	a, b := insertBook(t, db, "A"), insertBook(t, db, "B")
	shown := []int64{b, a} // the order doesn't matter
	late := addEdition(t, db, b, "B2")
	for _, bad := range [][]int64{shown, {}, {a}, {a, b, late, late}} {
		if err := s.JoinWorks(ctx, a, b, &JoinShown{Editions: bad}); !errors.Is(err, ErrChanged) {
			t.Errorf("JoinWorks with %v: %v", bad, err)
		}
		if err := s.SeparateEdition(ctx, b, bad); !errors.Is(err, ErrChanged) {
			t.Errorf("SeparateEdition with %v: %v", bad, err)
		}
	}
	for range 2 {
		if err := s.JoinWorks(ctx, a, b, &JoinShown{Editions: []int64{a, b, late}}); err != nil {
			t.Errorf("JoinWorks: %v", err)
		}
	}
	if work(t, db, a) != work(t, db, b) {
		t.Error("not joined")
	}
	for range 2 {
		if err := s.SeparateEdition(ctx, a, []int64{a, b, late}); err != nil {
			t.Errorf("SeparateEdition: %v", err)
		}
	}
	if work(t, db, a) == work(t, db, b) || work(t, db, late) != work(t, db, b) {
		t.Error("not separated")
	}
	_, joinErr := s.PreviewJoin(ctx, a, 9999)
	_, sepErr := s.PreviewSeparate(ctx, 9999)
	for _, err := range []error{joinErr, sepErr, s.SeparateEdition(ctx, 9999, nil)} {
		if !errors.Is(err, ErrBookNotFound) {
			t.Errorf("unknown book: %v", err)
		}
	}
}

// A join is refused if more people have both books than the owner was shown,
// and goes ahead if fewer do.
func TestJoinShownBoth(t *testing.T) {
	s, db, _ := newRegroupService(t)
	ctx := t.Context()
	a, b := insertBook(t, db, "A"), insertBook(t, db, "B")
	u, _ := authtest.Login(t, db)
	mustAdd(t, s, u.ID, a)
	shown := &JoinShown{Editions: []int64{a, b}} // nobody has both
	mustAdd(t, s, u.ID, b)
	if err := s.JoinWorks(ctx, a, b, shown); !errors.Is(err, ErrChanged) {
		t.Errorf("JoinWorks: %v, want ErrChanged", err)
	}
	if n := countEntries(t, db); n != 2 {
		t.Errorf("%d entries after a refused join, want 2", n)
	}
	shown.Both = 2
	if err := s.JoinWorks(ctx, a, b, shown); err != nil {
		t.Errorf("JoinWorks when fewer people have both: %v", err)
	}
}

// Every pair is listed, and joining them all leaves none.
func TestDuplicates(t *testing.T) {
	s, db, _ := newRegroupService(t)
	emma := insertBook(t, db, "Emma")
	insertBook(t, db, "Unlike")
	emma2, emma3 := insertBook(t, db, "Emma: A Novel"), insertBook(t, db, "EMMA")
	addEdition(t, db, emma2, "Emma (again)")
	// Only Open Library's work links these two.
	stone, pierre := insertBook(t, db, "Stone"), insertBook(t, db, "Pierre")
	if _, err := db.ExecContext(t.Context(), `UPDATE books SET openlibrary_work = 'OL1W' WHERE id IN ($1, $2)`, stone, pierre); err != nil {
		t.Fatal(err)
	}
	list := func() (out [][2]int64) {
		t.Helper()
		ds, err := s.Duplicates(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range ds {
			out = append(out, [2]int64{d.Book.ID, d.Other.ID})
		}
		return out
	}
	got := list()
	if want := [][2]int64{{emma2, emma}, {emma3, emma}, {emma3, emma2}, {pierre, stone}}; !slices.Equal(got, want) {
		t.Fatalf("Duplicates = %v, want %v", got, want)
	}
	for _, p := range got {
		if err := s.JoinWorks(t.Context(), p[0], p[1], nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := list(); got != nil {
		t.Errorf("after joining: %v", got)
	}
}

// A book without an author looks like those of several authors. Each pair is
// listed, because only the owner can tell which one is real.
func TestDuplicatesWithoutAuthor(t *testing.T) {
	s, db, _ := newRegroupService(t)
	poems := func(authors string) int64 {
		t.Helper()
		id := insertBook(t, db, "Poems")
		if _, err := db.ExecContext(t.Context(), `UPDATE books SET authors = $1 WHERE id = $2`, authors, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	keats, yeats := poems(`["John Keats"]`), poems(`["W. B. Yeats"]`)
	unknown, unknown2 := poems(`[]`), poems(`[]`)
	ds, err := s.Duplicates(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got [][2]int64
	for _, d := range ds {
		got = append(got, [2]int64{d.Book.ID, d.Other.ID})
	}
	want := [][2]int64{{unknown, keats}, {unknown, yeats}, {unknown2, keats}, {unknown2, yeats}, {unknown2, unknown}}
	if !slices.Equal(got, want) {
		t.Errorf("Duplicates = %v, want %v", got, want)
	}
}
