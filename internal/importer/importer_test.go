package importer_test

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/books/bookstest"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
	"github.com/bibliobud/bibliobud/internal/importer"
	"github.com/bibliobud/bibliobud/internal/importer/goodreads"
	"github.com/bibliobud/bibliobud/internal/importer/hardcover"
	"github.com/bibliobud/bibliobud/internal/library"
)

type fixture struct {
	db    *sql.DB
	books *books.Service
	lib   *library.Service
	imp   *importer.Service
	uid   int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := dbtest.Open(t)
	b, _ := bookstest.NewService(t, db)
	lib := library.New(db)
	u, _ := authtest.Login(t, db)
	return &fixture{db: db, books: b, lib: lib, imp: importer.New(b, lib, goodreads.Source, hardcover.Source), uid: u.ID}
}

func (f *fixture) run(t *testing.T, src importer.Source, path string) importer.Result {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	res, err := f.imp.Import(t.Context(), f.uid, src, file)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (f *fixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := f.db.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f *fixture) entry(t *testing.T, isbn string) library.Detail {
	t.Helper()
	b, err := f.books.ByISBN(t.Context(), isbn)
	if err != nil {
		t.Fatal(err)
	}
	d, err := f.lib.Get(t.Context(), f.uid, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// checkCounts compares got's counts with want's. Errors and Matches are
// ignored, as is Replaced, but got must list as many errors as it counts.
func checkCounts(t *testing.T, name string, got, want importer.Result) {
	t.Helper()
	if len(got.Errors) != got.ErrorCount {
		t.Errorf("%s: %d errors listed, %d counted", name, len(got.Errors), got.ErrorCount)
	}
	errs := got.Errors
	got.Errors, want.Errors, got.Matches, got.Replaced = nil, nil, nil, nil
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: %+v, want %+v; errors: %+v", name, got, want, errs)
	}
}

const (
	goodreadsCSV = "goodreads/testdata/goodreads.csv"
	hardcoverCSV = "hardcover/testdata/hardcover.csv"
)

func TestImportBothSourcesTwice(t *testing.T) {
	f := newFixture(t)

	res := f.run(t, hardcover.Source, hardcoverCSV)
	checkCounts(t, "hardcover", res, importer.Result{Created: 8, Skipped: 1, ErrorCount: 3})
	if res.Errors[0].Row != 9 || res.Errors[2].Row != 10 {
		t.Errorf("errors not by row: %+v", res.Errors)
	}
	checkCounts(t, "hardcover again", f.run(t, hardcover.Source, hardcoverCSV), importer.Result{Updated: 8, Skipped: 1, ErrorCount: 3})

	// Two Goodreads rows match books the Hardcover import stored, and
	// replace their ratings.
	checkCounts(t, "goodreads", f.run(t, goodreads.Source, goodreadsCSV), importer.Result{Created: 4, Updated: 2, ErrorCount: 2})
	checkCounts(t, "goodreads again", f.run(t, goodreads.Source, goodreadsCSV), importer.Result{Updated: 6, ErrorCount: 2})

	if n := f.count(t, `SELECT count(*) FROM books`); n != 12 {
		t.Errorf("%d books, want 12", n)
	}
	if n := f.count(t, `SELECT count(*) FROM books WHERE source = 'hardcover'`); n != 8 {
		t.Errorf("%d hardcover books, want 8", n)
	}
	if n := f.count(t, `SELECT count(*) FROM user_books WHERE user_id = $1`, f.uid); n != 12 {
		t.Errorf("%d entries, want 12", n)
	}
	// Owned: Shared Shelf Story and Cloud Edition (Hardcover), The Gate of
	// Stars (Goodreads; Shared Shelf Story already had its copy).
	if n := f.count(t, `SELECT count(*) FROM copies WHERE user_id = $1`, f.uid); n != 3 {
		t.Errorf("%d copies, want 3", n)
	}
	if n := f.count(t, `SELECT count(*) FROM shelves WHERE user_id = $1`, f.uid); n != 5 {
		t.Errorf("%d shelves, want 5 (Favourites, Sci-Fi, Paused, did-not-finish, borrowed)", n)
	}

	shared := f.entry(t, "9780000000019")
	if shared.Status != library.StatusRead || shared.Rating != 4 || shared.FinishedOn != "2022-12-31" ||
		shared.StartedOn != "2022-12-01" || shared.Notes != "borrowed from Jo\n\nA fine read." {
		t.Errorf("shared entry = %+v", shared.Entry)
	}
	if len(shared.Copies) != 1 || shared.Copies[0].Format != "hardcover" {
		t.Errorf("shared copies = %+v", shared.Copies)
	}
	if len(shared.Tags) != 2 || len(shared.Shelves) != 2 {
		t.Errorf("shared shelves %+v tags %+v", shared.Shelves, shared.Tags)
	}

	paused := f.entry(t, "0000000043")
	if paused.Status != library.StatusReading || len(paused.Shelves) != 2 {
		t.Errorf("paused = %+v %+v", paused.Entry, paused.Shelves)
	}
	if !paused.AddedAt.Equal(time.Date(2023, 5, 1, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("paused added_at = %v", paused.AddedAt)
	}
	if b, err := f.books.ByISBN(t.Context(), "9780000000088"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("ignored row stored a book: %+v, %v", b, err)
	}
	if n := f.count(t, `SELECT count(*) FROM books WHERE isbn13 IS NULL`); n != 4 {
		t.Errorf("%d books without ISBN, want 4", n)
	}
}

// Two rows of one file that are editions of the same work: the first is
// applied as always, and the second only adds to it.
func TestImportTwoEditions(t *testing.T) {
	f := newFixture(t)
	hard := importer.Record{Row: 2, ISBN13: "9780306406157", Title: "Two", Status: library.StatusReading, Rating: 4,
		Notes: "one", Shelves: []string{"a"}, Owned: true, Format: "hardcover"}
	paper := importer.Record{Row: 3, ISBN13: "9781861972712", Title: "Two", Status: library.StatusRead, Rating: 4,
		FinishedOn: "2024-02-01", Notes: "two", Shelves: []string{"b"}, Owned: true, Format: "paperback"}
	src := importer.Source{Name: "fake", BookSource: books.SourceGoodreads,
		Parse: func(io.Reader) ([]importer.Record, []importer.RowError, error) {
			return []importer.Record{hard, paper}, nil, nil
		}}
	run := func() importer.Result {
		t.Helper()
		res, err := f.imp.Import(t.Context(), f.uid, src, strings.NewReader(""))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	// Not grouped: two entries, as the import never groups.
	if res := run(); res.Created != 2 || res.ErrorCount != 0 ||
		len(res.Matches) != 1 || res.Matches[0].Book.ISBN13 != hard.ISBN13 || res.Matches[0].Other.ISBN13 != paper.ISBN13 {
		t.Fatalf("not grouped: %+v", res)
	}
	if res := run(); len(res.Matches) != 0 { // only new books
		t.Errorf("again: matches %+v", res.Matches)
	}
	a, b := f.entry(t, hard.ISBN13), f.entry(t, paper.ISBN13)
	if err := f.lib.Remove(t.Context(), f.uid, a.Book.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.lib.Remove(t.Context(), f.uid, b.Book.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.lib.JoinWorks(t.Context(), b.Book.ID, a.Book.ID, nil); err != nil {
		t.Fatal(err)
	}
	for i, created := range []int{1, 0} {
		res := run()
		if res.Created != created || res.Updated != 2-created || res.Failed != 0 {
			t.Errorf("run %d: %+v", i, res)
		}
		if len(res.Errors) != 1 || res.Errors[0].Row != 3 || !strings.HasSuffix(res.Errors[0].Message, ": status “Read” (kept “Reading”)") {
			t.Errorf("run %d: errors = %+v", i, res.Errors)
		}
		d := f.entry(t, paper.ISBN13)
		if d.Status != library.StatusReading || d.Rating != 4 || d.FinishedOn != "2024-02-01" || d.Notes != "one\n\ntwo" ||
			len(d.Shelves) != 2 || len(d.Copies) != 2 || d.Copies[0].BookID != a.Book.ID || d.Copies[1].BookID != b.Book.ID {
			t.Errorf("run %d: entry = %+v", i, d)
		}
	}
}

// Importing the same file again after its two editions were joined changes
// nothing, whichever row comes first. A changed row for the edition the
// entry shows still updates it, and one for the other edition doesn't.
func TestImportAfterJoin(t *testing.T) {
	for _, shownFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("shown edition first %v", shownFirst), func(t *testing.T) {
			f := newFixture(t)
			other := importer.Record{ISBN13: "9780306406157", Title: "Two", Status: library.StatusWanted, Rating: 3,
				StartedOn: "2024-01-01", Notes: "one", Shelves: []string{"a"}, Owned: true}
			shown := importer.Record{ISBN13: "9781861972712", Title: "Two", Status: library.StatusRead, Rating: 5,
				FinishedOn: "2024-02-01", Notes: "two", Shelves: []string{"b"}, Owned: true}
			run := func() importer.Result {
				t.Helper()
				recs := []importer.Record{other, shown}
				if shownFirst {
					slices.Reverse(recs)
				}
				recs[0].Row, recs[1].Row = 2, 3
				src := importer.Source{Name: "fake", BookSource: books.SourceHardcover,
					Parse: func(io.Reader) ([]importer.Record, []importer.RowError, error) { return recs, nil, nil }}
				res, err := f.imp.Import(t.Context(), f.uid, src, strings.NewReader(""))
				if err != nil || res.Failed != 0 {
					t.Fatalf("import: %+v, %v", res, err)
				}
				return res
			}
			same := func(what string, want library.Detail) {
				t.Helper()
				if got := f.entry(t, other.ISBN13); !reflect.DeepEqual(got, want) {
					t.Errorf("%s:\n got %+v\nwant %+v", what, got, want)
				}
			}
			run()
			a, b := f.entry(t, other.ISBN13), f.entry(t, shown.ISBN13)
			if err := f.lib.JoinWorks(t.Context(), b.Book.ID, a.Book.ID, nil); err != nil {
				t.Fatal(err)
			}
			joined := f.entry(t, other.ISBN13)
			if joined.Book.ID != b.Book.ID || joined.Status != library.StatusRead || joined.Rating != 5 ||
				!strings.Contains(joined.Notes, "Joined on") {
				t.Fatalf("joined = %+v", joined)
			}

			res := run()
			same("same file again", joined)
			reason := "your library shows another edition of this book"
			if shownFirst {
				reason = "an earlier row is for the same book"
			}
			want := reason + ", so this was left out: status “Want to read” (kept “Read”), rating 3 (kept 5)"
			if len(res.Errors) != 1 || res.Errors[0].Message != want {
				t.Errorf("errors = %+v, want %q", res.Errors, want)
			}

			other.Rating = 1
			run()
			same("changed row for the other edition", joined)

			shown.Rating = 4
			run()
			joined.Rating = 4
			same("changed row for the shown edition", joined)

			// Edited notes stay, in one piece.
			edited := "two, but better"
			if _, _, err := f.lib.Update(t.Context(), f.uid, b.Book.ID, library.Patch{Notes: &edited}); err != nil {
				t.Fatal(err)
			}
			shown.Notes = ""
			run()
			joined.Notes = edited + "\n\none"
			same("edited notes", joined)
			run()
			same("edited notes, again", joined)
		})
	}
}

func TestImportRowFailures(t *testing.T) {
	recs := []importer.Record{
		{Row: 2, ISBN13: "9780000000019"},                                          // unknown ISBN, no title
		{Row: 3, Title: "OK", Shelves: []string{"a\tb", strings.Repeat("x", 150)}}, // names cleaned
		{Row: 4, Title: "Skip me", Skip: "status Ignored"},
		{Row: 5, Title: strings.Repeat("T", 600), Notes: strings.Repeat("n", 20000)}, // trimmed to fit
	}
	src := importer.Source{Name: "test", Label: "Test", BookSource: books.SourceManual,
		Parse: func(io.Reader) ([]importer.Record, []importer.RowError, error) { return recs, nil, nil }}
	f := newFixture(t)
	res, err := f.imp.Import(t.Context(), f.uid, src, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	checkCounts(t, "test", res, importer.Result{Created: 2, Skipped: 1, Failed: 1, ErrorCount: 1})
	if res.Errors[0].Row != 2 || !strings.Contains(res.Errors[0].Message, "title") {
		t.Errorf("errors = %+v", res.Errors)
	}
	if n := f.count(t, `SELECT count(*) FROM shelves WHERE name = 'a b' OR length(name) = 100`); n != 2 {
		t.Errorf("%d cleaned shelves, want 2", n)
	}
	if n := f.count(t, `SELECT count(*) FROM user_books WHERE length(notes) = $1`, library.MaxNotes); n != 1 {
		t.Errorf("notes not truncated")
	}
}

// A row the library rejects stores nothing, not even its new book.
func TestImportRejectedRowStoresNoBook(t *testing.T) {
	recs := []importer.Record{
		{Row: 2, ISBN13: "9780000000019", Title: "Bad rating", Rating: 9},
		{Row: 3, Title: "Bad format", Shelves: []string{"ok"}, Format: "scroll", Owned: true},
	}
	src := importer.Source{Name: "test", Label: "Test", BookSource: books.SourceManual,
		Parse: func(io.Reader) ([]importer.Record, []importer.RowError, error) { return recs, nil, nil }}
	f := newFixture(t)
	res, err := f.imp.Import(t.Context(), f.uid, src, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	checkCounts(t, "test", res, importer.Result{Failed: 2, ErrorCount: 2})
	if !strings.HasPrefix(res.Errors[0].Message, "rating must") || !strings.HasPrefix(res.Errors[1].Message, "format is") {
		t.Errorf("errors = %+v", res.Errors)
	}
	if n := f.count(t, `SELECT count(*) FROM books`); n != 0 {
		t.Errorf("%d books stored, want 0", n)
	}
	if n := f.count(t, `SELECT count(*) FROM shelves`); n != 0 {
		t.Errorf("%d shelves stored, want 0", n)
	}
}

// A database error stops the import, but the Result still counts the rows
// committed before it, and they stay in the library.
func TestImportDatabaseErrorKeepsCounts(t *testing.T) {
	recs := []importer.Record{
		{Row: 2, Title: "Saved", ISBN13: "not an isbn"},
		{Row: 3, Title: "Boom"},
		{Row: 4, Title: "Never reached"},
	}
	src := importer.Source{Name: "test", Label: "Test", BookSource: books.SourceManual,
		Parse: func(io.Reader) ([]importer.Record, []importer.RowError, error) { return recs, nil, nil }}
	f := newFixture(t)
	if _, err := f.db.ExecContext(t.Context(), `CREATE TRIGGER boom BEFORE INSERT ON books
		WHEN NEW.title = 'Boom' BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	res, err := f.imp.Import(t.Context(), f.uid, src, strings.NewReader(""))
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v, want the trigger's", err)
	}
	checkCounts(t, "test", res, importer.Result{Created: 1, ErrorCount: 1}) // row 2's ignored ISBN
	if res.Applied() != 1 {
		t.Errorf("result = %+v", res)
	}
	if n := f.count(t, `SELECT count(*) FROM user_books WHERE user_id = $1`, f.uid); n != 1 {
		t.Errorf("%d entries, want 1", n)
	}
}

func TestImportErrors(t *testing.T) {
	f := newFixture(t)
	var fe *importer.FormatError
	if _, err := f.imp.Import(t.Context(), f.uid, hardcover.Source, strings.NewReader("a,b\n")); !errors.As(err, &fe) {
		t.Errorf("bad file: %v", err)
	}
	if _, ok := f.imp.Source("amazon"); ok {
		t.Error("found an unknown source")
	}
	if _, ok := f.imp.Source("goodreads"); !ok || len(f.imp.Sources()) != 2 {
		t.Errorf("sources = %+v", f.imp.Sources())
	}
}

func TestTooManyRows(t *testing.T) {
	var b strings.Builder
	b.WriteString("Title,Author,Status,ISBN 10,ISBN 13\n")
	for range importer.MaxRows + 1 {
		b.WriteString("T,A,Read,,\n")
	}
	var fe *importer.FormatError
	if _, _, err := hardcover.Parse(strings.NewReader(b.String())); !errors.As(err, &fe) {
		t.Errorf("err = %v, want a FormatError", err)
	}
}

// TestImportCorrectsRoundedRating imports a file again over ratings that an
// older version rounded up, or that the user changed: the file's rating
// replaces them, and the result says so, once.
func TestImportCorrectsRoundedRating(t *testing.T) {
	f := newFixture(t)
	first := f.run(t, hardcover.Source, hardcoverCSV)
	b := f.entry(t, "9780000000019").Book
	rounded := library.Rating(5)
	if _, _, err := f.lib.Update(t.Context(), f.uid, b.ID, library.Patch{Rating: &rounded}); err != nil {
		t.Fatal(err)
	}

	again := f.run(t, hardcover.Source, hardcoverCSV)
	if got := f.entry(t, "9780000000019").Rating; got != 4.5 {
		t.Errorf("rating = %v, want 4.5", got)
	}
	if len(again.Replaced) != 1 || again.Replaced[0].Book.ID != b.ID || again.Replaced[0].Old != 5 || again.Replaced[0].New != 4.5 {
		t.Errorf("replaced = %+v, want 5 to 4.5 for book %d", again.Replaced, b.ID)
	}
	if again.ErrorCount != first.ErrorCount {
		t.Errorf("a replaced rating counts as a problem: %+v", again.Errors)
	}
	if third := f.run(t, hardcover.Source, hardcoverCSV); len(third.Replaced) != 0 {
		t.Errorf("importing once more replaced %+v", third.Replaced)
	}
}

func TestHelpers(t *testing.T) {
	for in, want := range map[string]library.Rating{"": 0, "0": 0, "0.0": 0, "0.5": 0.5, "3.7": 3.7, "4.5": 4.5, "5": 5, "5.0": 5} {
		if got, err := importer.Rating(in); err != nil || got != want {
			t.Errorf("Rating(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"x", "-1", "5.5", "NaN"} {
		if _, err := importer.Rating(in); err == nil {
			t.Errorf("Rating(%q) succeeded", in)
		}
	}
	for in, want := range map[string]int{"2010-05-01": 2010, "May 1999": 1999, "12345": 0, "c. 850": 0, "": 0} {
		if got := importer.Year(in); got != want {
			t.Errorf("Year(%q) = %d, want %d", in, got, want)
		}
	}
	if got, err := importer.Date("d", "2024-03-01T10:00:00Z", time.DateOnly); err != nil || got != "2024-03-01" {
		t.Errorf("Date = %q, %v", got, err)
	}
	if got := importer.SplitList(" a, B ;b,, c", ",;"); strings.Join(got, "|") != "a|B|c" {
		t.Errorf("SplitList = %q", got)
	}
	for in, want := range map[string]string{"Mass Market Paperback": "paperback", "Kindle Edition": "ebook",
		"Audible Audio": "audiobook", "Hardcover": "hardcover", "Book": "", "": ""} {
		if got := importer.Format(in); got != want {
			t.Errorf("Format(%q) = %q, want %q", in, got, want)
		}
	}
	if got := importer.Format("", "Ebook"); got != "ebook" {
		t.Errorf("Format fallback = %q", got)
	}
}

// A book on several rows with different dates was read several times, and a
// date that was corrected by hand stays.
func TestImportReadings(t *testing.T) {
	f := newFixture(t)
	row := func(n int, started, finished string, readCount int) importer.Record {
		return importer.Record{Row: n, ISBN13: "9780306406157", Title: "Two", Status: library.StatusRead,
			StartedOn: started, FinishedOn: finished, ReadCount: readCount}
	}
	recs := []importer.Record{row(2, "2020-01-01", "2020-02-01", 0), row(3, "2024-01-01", "2024-02-01", 1), row(4, "", "", 1_000_000)}
	src := importer.Source{Name: "fake", BookSource: books.SourceHardcover,
		Parse: func(io.Reader) ([]importer.Record, []importer.RowError, error) { return recs, nil, nil }}
	for i, wantErrors := range []int{0, 1} {
		res, err := f.imp.Import(t.Context(), f.uid, src, strings.NewReader(""))
		if err != nil || res.Failed != 0 || len(res.Errors) != wantErrors {
			t.Fatalf("run %d: %+v, %v; want %d problems", i, res, err, wantErrors)
		}
		if wantErrors == 1 && res.Errors[0] != (importer.RowError{Row: 3,
			Message: "you have another date for this reading, so this was left out: finish date 1 February 2024 (kept 9 February 2024)"}) {
			t.Errorf("run %d: %+v", i, res.Errors)
		}
		d := f.entry(t, "9780306406157")
		if len(d.Readings) != 100 || d.Readings[0].StartedOn != "2024-01-01" || d.Readings[1].StartedOn != "2020-01-01" {
			t.Fatalf("run %d: %d readings, starting with %+v", i, len(d.Readings), d.Readings[:2])
		}
		if _, err := f.lib.UpdateReading(t.Context(), f.uid, d.Readings[0].ID,
			library.ReadingDates{StartedOn: "2024-01-01", FinishedOn: "2024-02-09"}); err != nil {
			t.Fatal(err)
		}
	}
}

// The steps of a person who corrects the only date Goodreads gives.
func TestImportCorrectedGoodreadsDate(t *testing.T) {
	f := newFixture(t)
	recs := []importer.Record{{Row: 2, ISBN13: "9780306406157", Title: "Once", Status: library.StatusRead, FinishedOn: "2023-04-02", ReadCount: 1}}
	src := importer.Source{Name: "fake", BookSource: books.SourceGoodreads,
		Parse: func(io.Reader) ([]importer.Record, []importer.RowError, error) { return recs, nil, nil }}
	for run, wantErrors := range []int{0, 1, 1} {
		res, err := f.imp.Import(t.Context(), f.uid, src, strings.NewReader(""))
		if err != nil || len(res.Errors) != wantErrors {
			t.Fatalf("run %d: %+v, %v; want %d problems", run, res, err, wantErrors)
		}
		if wantErrors == 1 && !strings.HasSuffix(res.Errors[0].Message, "so this was left out: finish date 2 April 2023") {
			t.Errorf("run %d: %+v", run, res.Errors)
		}
		d := f.entry(t, "9780306406157")
		if len(d.Readings) != 1 || run > 0 && d.FinishedOn != "2023-04-05" {
			t.Fatalf("run %d: readings = %+v, want one", run, d.Readings)
		}
		if _, err := f.lib.UpdateReading(t.Context(), f.uid, d.Readings[0].ID, library.ReadingDates{FinishedOn: "2023-04-05"}); err != nil {
			t.Fatal(err)
		}
	}
}
