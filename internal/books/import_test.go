package books_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/books/bookstest"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
)

func TestAddImported(t *testing.T) {
	svc, _ := bookstest.NewService(t, dbtest.Open(t))
	ctx := t.Context()

	nb := books.NewBook{
		ISBN: "0441013597", Title: strings.Repeat("T", books.MaxTitleLen+10), Authors: []string{"Frank Herbert", " "},
		PublishedYear: 99999, PageCount: -3, Source: books.SourceHardcover,
	}
	b, created, err := svc.AddImported(ctx, nb)
	if err != nil || !created {
		t.Fatalf("AddImported = %+v, %v, %v", b, created, err)
	}
	if len([]rune(b.Title)) != books.MaxTitleLen || b.PublishedYear != 0 || b.PageCount != 0 ||
		len(b.Authors) != 1 || b.Source != books.SourceHardcover {
		t.Errorf("not trimmed to fit: %+v", b)
	}
	// The same ISBN again returns the stored book, unchanged.
	nb.Title = "Other"
	again, created, err := svc.AddImported(ctx, nb)
	if err != nil || created || again.ID != b.ID || again.Title != b.Title {
		t.Errorf("second AddImported = %+v, %v, %v", again, created, err)
	}
	var ve *books.ValidationError
	if _, _, err := svc.AddImported(ctx, books.NewBook{Title: " ", Source: books.SourceGoodreads}); !errors.As(err, &ve) {
		t.Errorf("blank title: %v", err)
	}
}

func TestFindUnnumbered(t *testing.T) {
	svc, _ := bookstest.NewService(t, dbtest.Open(t))
	ctx := t.Context()
	if _, err := svc.FindUnnumbered(ctx, "Untitled", nil); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("empty table: %v", err)
	}
	first, _, err := svc.AddImported(ctx, books.NewBook{Title: "Untitled", Authors: []string{"A", "B"}, Source: books.SourceGoodreads})
	if err != nil {
		t.Fatal(err)
	}
	svc.AddImported(ctx, books.NewBook{Title: "Untitled", Authors: []string{"A", "B"}, Source: books.SourceGoodreads})
	svc.AddImported(ctx, books.NewBook{ISBN: "9780441013593", Title: "Untitled", Authors: []string{"A", "B"}, Source: books.SourceGoodreads})

	got, err := svc.FindUnnumbered(ctx, " Untitled ", []string{"A", " B", ""})
	if err != nil || got.ID != first.ID {
		t.Errorf("FindUnnumbered = %+v, %v; want the oldest, id %d", got, err, first.ID)
	}
	for _, authors := range [][]string{{"A"}, {"B", "A"}, nil} {
		if _, err := svc.FindUnnumbered(ctx, "Untitled", authors); !errors.Is(err, books.ErrNotFound) {
			t.Errorf("authors %q matched", authors)
		}
	}
}
