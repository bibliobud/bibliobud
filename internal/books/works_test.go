package books_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/books/bookstest"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
)

func TestMatches(t *testing.T) {
	db := dbtest.Open(t)
	svc, _ := bookstest.NewService(t, db)
	ctx := t.Context()
	add := func(title string, authors ...string) books.Book {
		t.Helper()
		b, err := svc.Add(ctx, books.NewBook{Title: title, Authors: authors, Source: books.SourceManual})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	matches := func(b books.Book) []int64 {
		t.Helper()
		ids, err := books.Matches(ctx, db, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}

	for _, tt := range []struct {
		title   string
		authors []string
		other   string
		by      []string
		want    bool
	}{
		{"Weyward", []string{"Emilia Hart"}, "WEYWARD: A Novel", []string{"Emilia Hart"}, true},
		{"Weyward 2", []string{"Emilia Hart"}, "Weyward 2", nil, true}, // no author to compare
		{"The Hobbit", []string{"J.R.R. Tolkien"}, "The Hobbit (Middle-earth #0)", []string{"Alan Lee", "J. R. R. Tolkien"}, true},
		{"Philosopher's Stone", []string{"X"}, "Philosopher’s  stone", []string{"x"}, true},
		{"L'Étranger", []string{"Albert Camus"}, "L'ÉTRANGER", []string{"Albert Camus"}, true},
		{"(Untitled)", []string{"X"}, "Untitled", []string{"X"}, true},
		{"Emma", []string{"Jane Austen"}, "Emma", []string{"Someone Else"}, false},
		{"Dune", []string{"Frank Herbert"}, "Dune Messiah", []string{"Frank Herbert"}, false},
		{"100% Wool_", []string{"X"}, "100 Percent Wool", []string{"X"}, false},
		{"???", []string{"X"}, "???", []string{"X"}, false}, // nothing to compare
	} {
		a, b := add(tt.title, tt.authors...), add(tt.other, tt.by...)
		for _, pair := range [][2]books.Book{{a, b}, {b, a}} {
			if got := slices.Contains(matches(pair[0]), pair[1].WorkID); got != tt.want {
				t.Errorf("%q matches %q: %v, want %v", pair[0].Title, pair[1].Title, got, tt.want)
			}
		}
	}

	// A work is listed once, and never the book's own.
	first := add("Persuasion", "Jane Austen")
	want := []int64{first.WorkID}
	for i := range 8 {
		b := add(fmt.Sprintf("Persuasion: %d", i), "Jane Austen")
		if i >= 2 {
			want = append(want, b.WorkID)
		} else if _, err := db.ExecContext(ctx, `UPDATE books SET work_id = $1 WHERE id = $2`, first.WorkID, b.ID); err != nil {
			t.Fatal(err)
		}
	}
	last := add("Persuasion", "Jane Austen")
	if got := matches(last); !slices.Equal(got, want) {
		t.Errorf("Matches = %v, want %v", got, want)
	}

	// Open Library's work id is enough, whatever the titles say.
	var byWork []books.Book
	for _, nb := range []books.NewBook{
		{Title: "Stone", OpenLibraryWork: "OL1W"}, {Title: "Pierre", OpenLibraryWork: "OL1W"},
		{Title: "Steen", OpenLibraryWork: "OL2W"}, {Title: "Sten", OpenLibraryWork: "nonsense"}, {Title: "Kivi", OpenLibraryWork: "nonsense"},
	} {
		nb.Source = books.SourceOpenLibrary
		b, err := svc.Add(ctx, nb)
		if err != nil {
			t.Fatal(err)
		}
		byWork = append(byWork, b)
	}
	if got := matches(byWork[0]); !slices.Equal(got, []int64{byWork[1].WorkID}) {
		t.Errorf("by Open Library work: %v", got)
	}
	if got := matches(byWork[3]); len(got) != 0 || byWork[3].OpenLibraryWork != "" {
		t.Errorf("invalid work id %q matches %v", byWork[3].OpenLibraryWork, got)
	}
	if got := matches(first); slices.Contains(got, first.WorkID) {
		t.Errorf("a book matches its own work: %v", got)
	}
	if _, err := books.Matches(ctx, db, 9999); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("unknown book: %v", err)
	}
}

// SearchWorks returns the oldest matching edition of each work.
func TestSearchWorks(t *testing.T) {
	db := dbtest.Open(t)
	svc, _ := bookstest.NewService(t, db)
	add := func(title, isbn string) books.Book {
		t.Helper()
		b, err := svc.Add(t.Context(), books.NewBook{Title: title, ISBN: isbn, Source: books.SourceManual})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	old, hard, paper := add("Mansfield Park", ""), add("Emma", ""), add("Emma, again", "9780306406157")
	if _, err := db.ExecContext(t.Context(), `UPDATE books SET work_id = $1 WHERE id IN ($2, $3)`, old.WorkID, hard.ID, paper.ID); err != nil {
		t.Fatal(err)
	}
	other := add("Emma Brown", "")
	for q, want := range map[string][]int64{
		"emma": {hard.ID, other.ID}, "again": {paper.ID}, "0-306-40615-2": {paper.ID}, "": nil, `"`: nil, "zzz": nil,
	} {
		bs, err := books.SearchWorks(t.Context(), db, q, 0)
		var got []int64
		for _, b := range bs {
			got = append(got, b.ID)
		}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("SearchWorks(%q) = %v, %v; want %v", q, got, err, want)
		}
	}
}

// A lookup stores Open Library's work id. It asks for the work's authors
// only if the edition has none.
func TestLookupWorkAndAuthors(t *testing.T) {
	svc, ol := bookstest.NewService(t, dbtest.Open(t))
	ol.AddEdition("9780306406157", bookstest.Edition{Title: "A", Work: "OL1W", WorkAuthors: []string{"Ann"}})
	ol.AddEdition("9781861972712", bookstest.Edition{Title: "B", Authors: []string{"Bob"}, Work: "OL2W", WorkAuthors: []string{"Ann"}})
	ol.AddEdition("9780140328721", bookstest.Edition{Title: "C", Authors: []string{"Cy"}})
	for _, tt := range []struct {
		isbn, work, author string
		requests           int64
	}{
		{"9780306406157", "OL1W", "Ann", 2}, {"9781861972712", "OL2W", "Bob", 1}, {"9780140328721", "", "Cy", 1},
	} {
		before := ol.Requests.Load()
		b, _, err := svc.Lookup(t.Context(), tt.isbn)
		if n := ol.Requests.Load() - before; n != tt.requests {
			t.Errorf("Lookup(%s) sent %d requests, want %d", tt.isbn, n, tt.requests)
		}
		if err != nil || b.OpenLibraryWork != tt.work || !slices.Equal(b.Authors, []string{tt.author}) {
			t.Errorf("Lookup(%s) = %+v, %v", tt.isbn, b, err)
		}
		if stored, err := svc.ByID(t.Context(), b.ID); err != nil || stored.OpenLibraryWork != tt.work {
			t.Errorf("stored %+v, %v", stored, err)
		}
	}
}

// Someone who can fill in the author gets what is known, and nothing is
// stored. The plain Lookup stores such a book.
func TestLookupWithAuthor(t *testing.T) {
	svc, ol := bookstest.NewService(t, dbtest.Open(t))
	ol.AddEdition("9780306406157", bookstest.Edition{Title: "A", Work: "OL1W", CoverID: 7})
	ol.AddEdition("9781861972712", bookstest.Edition{Title: "B", Work: "OL2W", WorkAuthors: []string{"Ann"}})

	_, err := svc.LookupWithAuthor(t.Context(), "9780306406157")
	var noAuthor *books.NoAuthorError
	if !errors.As(err, &noAuthor) {
		t.Fatalf("err = %v, want a NoAuthorError", err)
	}
	if nb := noAuthor.Book; nb.ISBN != "9780306406157" || nb.Title != "A" || nb.OpenLibraryWork != "OL1W" || !books.IsCover(nb.CoverURL) {
		t.Errorf("known about it: %+v", nb)
	}
	if _, err := svc.ByISBN(t.Context(), "9780306406157"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("it was stored: %v", err)
	}
	if b, err := svc.LookupWithAuthor(t.Context(), "9781861972712"); err != nil || !slices.Equal(b.Authors, []string{"Ann"}) {
		t.Errorf("with an author = %+v, %v", b, err)
	}
	stored, created, err := svc.Lookup(t.Context(), "9780306406157")
	if err != nil || !created {
		t.Fatalf("Lookup = %+v, %v, %v", stored, created, err)
	}
	if b, err := svc.LookupWithAuthor(t.Context(), "9780306406157"); err != nil || b.ID != stored.ID {
		t.Errorf("already stored = %+v, %v", b, err)
	}
}
