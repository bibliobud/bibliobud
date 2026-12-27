package books_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/books/bookstest"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
)

func TestColumns(t *testing.T) {
	if got, want := books.Columns(""), "id, work_id, isbn13, title, authors, publisher, published_year, page_count, cover_url, source, openlibrary_work, created_at"; got != want {
		t.Errorf("Columns(\"\") = %q, want %q", got, want)
	}
	if got, want := books.Columns("b"), "b.id, b.work_id, b.isbn13, b.title, b.authors, b.publisher, b.published_year, b.page_count, b.cover_url, b.source, b.openlibrary_work, b.created_at"; got != want {
		t.Errorf("Columns(\"b\") = %q, want %q", got, want)
	}
}

func TestScanAliasedWithExtra(t *testing.T) {
	db := dbtest.Open(t)
	svc, _ := bookstest.NewService(t, db)
	ctx := context.Background()

	full, err := svc.Add(ctx, books.NewBook{
		ISBN: "9780140328721", Title: "Fantastic Mr Fox", Authors: []string{"Roald Dahl"},
		Publisher: "Puffin", PublishedYear: 1988, PageCount: 96, Source: books.SourceManual,
		OpenLibraryWork: "OL1W",
	})
	if err != nil {
		t.Fatal(err)
	}
	// No ISBN, year, pages or authors: the nullable columns are NULL.
	sparse, err := svc.Add(ctx, books.NewBook{Title: "Untitled Notes", Source: books.SourceManual})
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []books.Book{full, sparse} {
		var n int
		got, err := books.Scan(db.QueryRowContext(ctx,
			`SELECT `+books.Columns("x")+`, 42 FROM books x WHERE x.id = $1`, want.ID), &n)
		if err != nil {
			t.Fatalf("Scan %d: %v", want.ID, err)
		}
		if n != 42 {
			t.Errorf("Scan %d: extra = %d, want 42", want.ID, n)
		}
		if got.Authors == nil {
			t.Errorf("Scan %d: authors is nil, want empty", want.ID)
		}
		got.CreatedAt, want.CreatedAt = time.Time{}, time.Time{}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Scan = %+v, want %+v", got, want)
		}
	}
}

func TestScanMalformedAuthors(t *testing.T) {
	db := dbtest.Open(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx,
		`INSERT INTO books (work_id, title, authors, publisher, cover_url, source, created_at)
		 VALUES ($1, 'Bad', 'not json', '', '', 'manual', $2)`, dbtest.NewWork(t, db), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := books.Scan(db.QueryRowContext(ctx, `SELECT `+books.Columns("")+` FROM books`)); err == nil {
		t.Error("Scan of malformed authors succeeded")
	}
}
