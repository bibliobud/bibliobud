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
		ws, err := svc.Matches(ctx, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		ids := []int64{}
		for _, w := range ws {
			if len(w.Editions) == 0 {
				t.Errorf("work %d has no editions", w.ID)
			}
			ids = append(ids, w.ID)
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

	// A work is listed once, with all its editions, and never the book's own.
	first := add("Persuasion", "Jane Austen")
	for i := range books.MaxMatches + 2 {
		b := add(fmt.Sprintf("Persuasion: %d", i), "Jane Austen")
		if i < 2 {
			if _, err := db.ExecContext(ctx, `UPDATE books SET work_id = $1 WHERE id = $2`, first.WorkID, b.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	last := add("Persuasion", "Jane Austen")
	ws, err := svc.Matches(ctx, last.ID)
	if err != nil || len(ws) != books.MaxMatches || ws[0].ID != first.WorkID || len(ws[0].Editions) != 3 {
		t.Errorf("Matches = %+v, %v", ws, err)
	}
	if got := matches(first); slices.Contains(got, first.WorkID) {
		t.Errorf("a book matches its own work: %v", got)
	}
	if _, err := svc.Matches(ctx, 9999); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("unknown book: %v", err)
	}
}
