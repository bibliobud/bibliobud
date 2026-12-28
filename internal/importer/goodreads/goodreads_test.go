package goodreads

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/importer"
	"github.com/bibliobud/bibliobud/internal/library"
)

func parseFixture(t *testing.T) ([]importer.Record, []importer.RowError) {
	t.Helper()
	f, err := os.Open("testdata/goodreads.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	recs, errs, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	return recs, errs
}

func TestParseFixture(t *testing.T) {
	recs, errs := parseFixture(t)
	want := []importer.Record{
		{
			Row: 2, ISBN13: "9780000000057", ISBN10: "0000000051", Title: "The Gate of Stars",
			Authors: []string{"Ann Author", "Bo Writer", "Cy Penn"}, Publisher: "Invented Press",
			Year: 2001, Pages: 320, Status: library.StatusRead, Rating: 5,
			FinishedOn: "2023-04-02", ReadCount: 2, AddedOn: "2023-01-15",
			Notes:   "signed by the author\n\nLoved it.\nTwice.",
			Shelves: []string{"favourites"}, Owned: true, Format: "paperback",
		},
		{
			Row: 3, Title: "A Book Without Numbers", Authors: []string{"Di Quill"}, Year: 1987,
			Status: library.StatusWanted, AddedOn: "2023-02-01", Format: "ebook",
		},
		{
			Row: 4, ISBN13: "9780000000064", ISBN10: "000000006X", Title: "Rivers Under Glass",
			Authors: []string{"Ed Inkwell"}, Publisher: "Made Up Books", Year: 2015, Pages: 412,
			Status: library.StatusReading, AddedOn: "2023-03-10", Format: "hardcover",
		},
		{
			Row: 5, ISBN13: "9780000000071", ISBN10: "0000000078", Title: "The Long Interval",
			Authors: []string{"Fay Margin"}, Year: 2019, Rating: 2, AddedOn: "2023-03-11",
			Shelves: []string{"did-not-finish", "borrowed"}, Format: "audiobook",
		},
		{
			Row: 6, ISBN13: "9780000000019", ISBN10: "0000000019", Title: "Shared Shelf Story",
			Authors: []string{"Gil Page"}, Publisher: "Invented Press", Year: 2010, Pages: 250,
			Status: library.StatusRead, Rating: 4, FinishedOn: "2022-12-31", ReadCount: 1, AddedOn: "2022-11-02",
			Owned: true, Format: "hardcover",
		},
		{
			Row: 7, Title: "Odd Rating", Authors: []string{"Hal Serif"},
			Status: library.StatusRead, ReadCount: 1, AddedOn: "2023-05-05",
		},
	}
	if len(recs) != len(want) {
		t.Fatalf("got %d records, want %d", len(recs), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(recs[i], want[i]) {
			t.Errorf("row %d:\n got %+v\nwant %+v", want[i].Row, recs[i], want[i])
		}
	}
	wantErrs := []importer.RowError{
		{Row: 7, Message: `ignored rating "7": not a whole number from 0 to 5`},
		{Row: 7, Message: `ignored Date Read "not a date": not a date`},
	}
	if !reflect.DeepEqual(errs, wantErrs) {
		t.Errorf("errors = %+v, want %+v", errs, wantErrs)
	}
}

func TestParseFormatErrors(t *testing.T) {
	for _, in := range []string{
		"",
		"Title,Author\nx,y\n",
		"Book Id,Title,Author,ISBN,ISBN13\n",
	} {
		_, _, err := Parse(strings.NewReader(in))
		var fe *importer.FormatError
		if !errors.As(err, &fe) {
			t.Errorf("Parse(%q) = %v, want a FormatError", in, err)
		}
	}
	// A UTF-8 byte order mark and reordered columns are fine.
	recs, _, err := Parse(strings.NewReader("\uFEFFExclusive Shelf,ISBN13,ISBN,Author,Title\nread,,,A,T\n"))
	if err != nil || len(recs) != 1 || recs[0].Title != "T" || recs[0].Status != library.StatusRead {
		t.Errorf("BOM file: %+v, %v", recs, err)
	}
}

func TestUnwrap(t *testing.T) {
	for in, want := range map[string]string{`="0441013597"`: "0441013597", `=""`: "", "9780441013593": "9780441013593", `="`: `="`} {
		if got := unwrap(in); got != want {
			t.Errorf("unwrap(%q) = %q, want %q", in, got, want)
		}
	}
}
