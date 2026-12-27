package library

import (
	"database/sql"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
)

// What the user owns comes first, then their library, before the limit.
func TestMatches(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	page := insertBook(t, db, "Dune")
	var ids []int64
	for range MaxMatches + 3 {
		ids = append(ids, insertBook(t, db, "Dune"))
	}
	owned, wanted := ids[len(ids)-1], ids[len(ids)-2]
	paper := addEdition(t, db, owned, "Dune")
	if _, err := s.AddCopy(ctx, uid, owned, CopyInput{Format: "ebook"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ShowEdition(ctx, uid, paper); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Add(ctx, uid, wanted); err != nil {
		t.Fatal(err)
	}
	// Someone else's library doesn't count.
	other, _ := authtest.Login(t, db)
	if _, err := s.AddCopy(ctx, other.ID, ids[4], CopyInput{}); err != nil {
		t.Fatal(err)
	}

	ms, err := s.Matches(ctx, uid, page)
	if err != nil {
		t.Fatal(err)
	}
	var shown []int64
	for _, m := range ms {
		shown = append(shown, m.Shown.ID)
	}
	if want := []int64{paper, wanted, ids[0], ids[1], ids[2]}; !slices.Equal(shown, want) {
		t.Fatalf("matches show %v, want %v", shown, want)
	}
	if m := ms[0]; !m.InLibrary || len(m.Copies) != 1 || len(m.Editions) != 2 {
		t.Errorf("owned match = %+v", m)
	}
	if !ms[1].InLibrary || len(ms[1].Copies) != 0 || ms[2].InLibrary {
		t.Errorf("other matches = %+v", ms[1:])
	}
	if _, err := s.Matches(ctx, uid, 9999); !errors.Is(err, ErrBookNotFound) {
		t.Errorf("unknown book: %v", err)
	}
}

// CanLink agrees with what MoveEdition does.
func TestCanLink(t *testing.T) {
	for name, tt := range map[string]struct {
		setup func(t *testing.T, s *Service, db *sql.DB, uid, other, book int64)
		want  bool
	}{
		"alone":     {func(*testing.T, *Service, *sql.DB, int64, int64, int64) {}, true},
		"own entry": {func(t *testing.T, s *Service, db *sql.DB, uid, other, book int64) { mustAdd(t, s, uid, book) }, true},
		"another's": {func(t *testing.T, s *Service, db *sql.DB, uid, other, book int64) { mustAdd(t, s, other, book) }, false},
		"grouped":   {func(t *testing.T, s *Service, db *sql.DB, uid, other, book int64) { addEdition(t, db, book, "P") }, false},
	} {
		t.Run(name, func(t *testing.T) {
			s, db, uid := newService(t)
			other, _ := authtest.Login(t, db)
			book, target := insertBook(t, db, "A"), insertBook(t, db, "B")
			tt.setup(t, s, db, uid, other.ID, book)
			got, err := s.CanLink(t.Context(), uid, book)
			if err != nil || got != tt.want {
				t.Errorf("CanLink = %v, %v", got, err)
			}
			err = s.MoveEdition(t.Context(), uid, notOwner, book, target)
			if tt.want && err != nil || !tt.want && !errors.Is(err, ErrOwnerOnly) {
				t.Errorf("MoveEdition: %v", err)
			}
		})
	}
	s, _, uid := newService(t)
	if _, err := s.CanLink(t.Context(), uid, 9999); !errors.Is(err, ErrBookNotFound) {
		t.Errorf("unknown book: %v", err)
	}
}

func mustAdd(t *testing.T, s *Service, uid, book int64) {
	t.Helper()
	if _, _, err := s.Add(t.Context(), uid, book); err != nil {
		t.Fatal(err)
	}
}

// "I bought it" sent many times at once adds one copy of each edition.
func TestAddFirstCopy(t *testing.T) {
	s, db, uid := newService(t)
	hard := insertBook(t, db, "H")
	paper := addEdition(t, db, hard, "P")
	var wg sync.WaitGroup
	var added atomic.Int32
	for range 5 {
		for _, id := range []int64{hard, paper} {
			wg.Go(func() {
				ok, err := s.AddFirstCopy(t.Context(), uid, id)
				if err != nil {
					t.Error(err)
				}
				if ok {
					added.Add(1)
				}
			})
		}
	}
	wg.Wait()
	d, err := s.Get(t.Context(), uid, hard)
	if err != nil || len(d.Copies) != 2 || d.Copies[0].BookID == d.Copies[1].BookID || added.Load() != 2 {
		t.Errorf("copies = %+v, %v", d.Copies, err)
	}
	if _, err := s.AddFirstCopy(t.Context(), uid, 9999); !errors.Is(err, ErrBookNotFound) {
		t.Errorf("unknown book: %v", err)
	}
}

func TestSearch(t *testing.T) {
	s, db, uid := newService(t)
	hard := insertBook(t, db, "Emma")
	paper := addEdition(t, db, hard, "Emma in paperback")
	const isbn = "9780306406157"
	if _, err := db.ExecContext(t.Context(), `UPDATE books SET isbn13 = $1 WHERE id = $2`, isbn, hard); err != nil {
		t.Fatal(err)
	}
	want := func(q string, id int64, inLibrary bool) {
		t.Helper()
		got, err := s.Search(t.Context(), uid, q, 0)
		if err != nil || len(got) != 1 || got[0].Book.ID != id || got[0].Editions != 2 || got[0].InLibrary != inLibrary {
			t.Errorf("Search(%q) = %+v, %v; want book %d", q, got, err, id)
		}
	}
	want("emma", hard, false)
	want("paperback", paper, false)
	mustAdd(t, s, uid, paper) // the library shows the paperback
	want("emma", paper, true)
	want(isbn, hard, true)
}

func TestLikelyMatches(t *testing.T) {
	s, db, uid := newService(t)
	other, _ := authtest.Login(t, db)
	a, b, c := insertBook(t, db, "Emma"), insertBook(t, db, "Emma: A Novel"), insertBook(t, db, "Dune")
	stranger := insertBook(t, db, "Dune") // only on the server
	for _, id := range []int64{a, b, c} {
		mustAdd(t, s, uid, id)
	}
	mustAdd(t, s, other.ID, stranger)
	list := func(limit int, ids ...int64) [][2]int64 {
		t.Helper()
		ms, err := s.LikelyMatches(t.Context(), uid, ids, limit)
		if err != nil {
			t.Fatal(err)
		}
		var out [][2]int64
		for _, m := range ms {
			out = append(out, [2]int64{m.Book.ID, m.Other.ID})
		}
		return out
	}
	if got := list(10, a, b, c); !slices.Equal(got, [][2]int64{{a, b}}) {
		t.Errorf("got %v", got)
	}
	if got := list(10, b); !slices.Equal(got, [][2]int64{{b, a}}) {
		t.Errorf("only the second: %v", got)
	}
	if got := list(10, c); got != nil {
		t.Errorf("no match in the library: %v", got)
	}
	// Someone else has b, so it is a that can be linked.
	mustAdd(t, s, other.ID, b)
	if got := list(10, b); !slices.Equal(got, [][2]int64{{a, b}}) {
		t.Errorf("b is someone else's too: %v", got)
	}
	mustAdd(t, s, other.ID, a)
	if got := list(10, a, b); got != nil {
		t.Errorf("neither can be linked: %v", got)
	}
}
