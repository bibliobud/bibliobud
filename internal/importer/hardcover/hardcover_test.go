package hardcover

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/importer"
	"github.com/bibliobud/bibliobud/internal/library"
)

func TestParseFixture(t *testing.T) {
	f, err := os.Open("testdata/hardcover.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	recs, errs, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	want := []importer.Record{
		{
			Row: 2, ISBN13: "9780000000019", ISBN10: "0000000019", Title: "Shared Shelf Story",
			Authors: []string{"Gil Page"}, Publisher: "Invented Press", Year: 2010, Pages: 250,
			Status: library.StatusRead, Rating: 4.5, StartedOn: "2022-12-01", FinishedOn: "2022-12-31",
			AddedOn: "2022-11-02", Notes: "borrowed from Jo\n\nA fine read.",
			Shelves: []string{"Favourites", "Sci-Fi"}, Tags: []string{"space", "classic"},
			Owned: true, Format: "hardcover",
		},
		{
			Row: 3, ISBN13: "9780000000026", Title: "Quiet Harbour", Authors: []string{"Ivy Margin"},
			Year: 2020, Pages: 180, Status: library.StatusWanted, AddedOn: "2023-03-01",
		},
		{
			Row: 4, ISBN13: "9780000000033", ISBN10: "0000000035", Title: "The Clockmaker's Map",
			Authors: []string{"Jon Folio"}, Year: 2018, Pages: 300, Status: library.StatusReading,
			Rating: 0.5, StartedOn: "2023-04-10", AddedOn: "2023-04-01", Format: "paperback",
		},
		{
			Row: 5, ISBN10: "0000000043", Title: "Half Way There", Authors: []string{"Kim Leaf"},
			Status: library.StatusReading, Rating: 3, StartedOn: "2023-05-02", AddedOn: "2023-05-01",
			Shelves: []string{"Sci-Fi", PausedShelf},
		},
		{
			Row: 6, ISBN13: "9780000000057", ISBN10: "0000000051", Title: "Two Hands",
			Authors: []string{"Ann Author", "Bo Writer"}, Publisher: "Invented Press", Year: 2001,
			Pages: 320, Status: library.StatusDNF, Rating: 1.5, AddedOn: "2023-06-01",
		},
		{
			Row: 7, ISBN13: "9780000000088", Title: "Never Mind", Authors: []string{"Lou Spine"},
			AddedOn: "2023-07-01", Skip: "status Ignored",
		},
		{
			Row: 8, Title: "Cloud Edition", Authors: []string{"Mo Byte"}, Year: 2021,
			Status: library.StatusRead, Rating: 5, FinishedOn: "2023-08-15", AddedOn: "2023-08-01",
			Owned: true, Format: "ebook",
		},
		{
			Row: 9, ISBN13: "12345", Title: "Mystery Numbers", Authors: []string{"Ned Rule"},
			AddedOn: "2023-09-01",
		},
		{
			Row: 10, ISBN10: "0000000094", Title: "Bad Calendar", Authors: []string{"Oli Gutter"},
			Status: library.StatusRead, Rating: 4, AddedOn: "2023-10-01", Format: "audiobook",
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
		{Row: 9, Message: `ignored status "Reading Soon": not a known Hardcover status`},
		{Row: 10, Message: `ignored Date Finished "2023-02-30": not a date`},
	}
	if !reflect.DeepEqual(errs, wantErrs) {
		t.Errorf("errors = %+v, want %+v", errs, wantErrs)
	}
}

func TestStatuses(t *testing.T) {
	for in, want := range map[string]library.Status{
		"Want to Read": library.StatusWanted, "want_to_read": library.StatusWanted,
		"CURRENTLY-READING": library.StatusReading, "Did Not Finish": library.StatusDNF,
	} {
		st, ok := statuses[statusKey(in)]
		if !ok || st.status != want {
			t.Errorf("%q = %+v, %v; want %q", in, st, ok, want)
		}
	}
}

func TestMissingColumns(t *testing.T) {
	_, _, err := Parse(strings.NewReader("Title,Author,Status\nT,A,Read\n"))
	if err == nil || !strings.Contains(err.Error(), `"ISBN 10", "ISBN 13"`) {
		t.Errorf("err = %v", err)
	}
}
