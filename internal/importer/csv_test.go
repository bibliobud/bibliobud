package importer_test

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/importer"
	"github.com/bibliobud/bibliobud/internal/importer/goodreads"
	"github.com/bibliobud/bibliobud/internal/importer/hardcover"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// cutAfter returns s up to and including the first occurrence of mark.
func cutAfter(t *testing.T, s, mark string) string {
	t.Helper()
	before, _, ok := strings.Cut(s, mark)
	if !ok {
		t.Fatalf("the test export lacks %q", mark)
	}
	return before + mark
}

// Each case cuts a test export off at a different place. The rows before
// the cut must come out as they do from the whole file.
func TestParseCutOffFile(t *testing.T) {
	for _, tc := range []struct {
		name    string
		src     importer.Source
		path    string
		cut     string // the file ends right after this
		rows    int    // how many rows come out, with the cut one
		invalid string // the last row's Invalid message
	}{
		{"in a title", goodreads.Source, goodreadsCSV, "1005,Shar", 5,
			"not imported: the row has 2 of 24 columns; the file may be cut off, so export it again"},
		{"in a quoted field", goodreads.Source, goodreadsCSV, `"did-not-finish, bor`, 4,
			"not imported: the row has 17 of 24 columns; the file may be cut off, so export it again"},
		{"in a Hardcover row", hardcover.Source, hardcoverCSV, "Quiet Harb", 2,
			"not imported: the row has 1 of 37 columns; the file may be cut off, so export it again"},
		{"between rows", goodreads.Source, goodreadsCSV, "to-read,,,,0,0\n", 2, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			whole := readFile(t, tc.path)
			want, _, err := tc.src.Parse(strings.NewReader(whole))
			if err != nil {
				t.Fatal(err)
			}
			want = want[:tc.rows]
			if tc.invalid != "" {
				last := &want[tc.rows-1]
				*last = importer.Record{Row: last.Row, Invalid: tc.invalid}
			}
			got, _, err := tc.src.Parse(strings.NewReader(cutAfter(t, whole, tc.cut)))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v\nwant %+v", got, want)
			}
		})
	}
}

// Cut right after a Goodreads row's last comma, the row still has every
// field, so the cut goes unnoticed. Only the owned copy is lost.
func TestParseCutInLastColumn(t *testing.T) {
	whole := readFile(t, goodreadsCSV)
	want, _, err := goodreads.Parse(strings.NewReader(whole))
	if err != nil {
		t.Fatal(err)
	}
	want = want[:1]
	want[0].Owned = false
	got, _, err := goodreads.Parse(strings.NewReader(cutAfter(t, whole, "signed by the author,2,")))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

// A short row fails alone, wherever it is: it adds no book, and the rows
// around it are imported. The whole file then adds what was missing.
func TestImportShortRows(t *testing.T) {
	whole := readFile(t, goodreadsCSV)
	for _, tc := range []struct {
		name, content string
		created, row  int
		problems      int // with those of the rows that are imported
	}{
		{"cut-off file", cutAfter(t, whole, "1005,Shar"), 4, 6, 1},
		{"short row in the middle", strings.Replace(whole, "1003,Rivers Under Glass,", "1003,Riv\n1003,Rivers Under Glass,", 1), 6, 4, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			res, err := f.imp.Import(t.Context(), f.uid, goodreads.Source, strings.NewReader(tc.content))
			if err != nil {
				t.Fatal(err)
			}
			checkCounts(t, tc.name, res, importer.Result{Created: tc.created, Failed: 1, ErrorCount: tc.problems})
			if res.Errors[0].Row != tc.row || !strings.Contains(res.Errors[0].Message, "2 of 24 columns") {
				t.Errorf("errors = %+v, want row %d first", res.Errors, tc.row)
			}
			if n := f.count(t, `SELECT count(*) FROM books`); n != tc.created {
				t.Errorf("%d books, want %d: the short row stored one", n, tc.created)
			}

			f.run(t, goodreads.Source, goodreadsCSV)
			if n := f.count(t, `SELECT count(*) FROM books`); n != 6 {
				t.Errorf("%d books after importing the whole file, want 6", n)
			}
		})
	}
}
