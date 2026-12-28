// Package goodreads parses Goodreads' library export ("Export Library"
// on goodreads.com/review/import). The mapping is in "Import" in
// docs/design.md.
package goodreads

import (
	"fmt"
	"io"
	"strings"

	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/importer"
	"github.com/bibliobud/bibliobud/internal/library"
)

// Source is the Goodreads import source.
var Source = importer.Source{
	Name:       "goodreads",
	Label:      "Goodreads",
	BookSource: books.SourceGoodreads,
	Parse:      Parse,
}

// statuses maps Goodreads' three built-in exclusive shelves to statuses.
var statuses = map[string]library.Status{
	"to-read":           library.StatusWanted,
	"currently-reading": library.StatusReading,
	"read":              library.StatusRead,
}

// Goodreads writes dates as 2006/01/02; accept ISO too.
var dateLayouts = []string{"2006/01/02", "2006-01-02"}

// Parse reads a Goodreads CSV export.
func Parse(r io.Reader) ([]importer.Record, []importer.RowError, error) {
	t, err := importer.OpenTable(r, "Title", "Author", "ISBN", "ISBN13", "Exclusive Shelf")
	if err != nil {
		return nil, nil, err
	}
	return t.Rows(parseRow)
}

func parseRow(row importer.Row) (importer.Record, bool, []string) {
	var problems []string
	note := func(err error) {
		if err != nil {
			problems = append(problems, err.Error())
		}
	}
	rec := importer.Record{
		ISBN13:    unwrap(row.Get("ISBN13")),
		ISBN10:    unwrap(row.Get("ISBN")),
		Title:     row.Get("Title"),
		Publisher: row.Get("Publisher"),
		Pages:     importer.Count(row.Get("Number of Pages")),
		ReadCount: importer.Count(row.Get("Read Count")),
		Notes:     importer.Notes(row.Get("Private Notes"), reviewText(row.Get("My Review"))),
		Owned:     importer.Count(row.Get("Owned Copies")) > 0,
		Format:    importer.Format(row.Get("Binding")),
	}
	if a := row.Get("Author"); a != "" {
		rec.Authors = append(rec.Authors, a)
	}
	rec.Authors = append(rec.Authors, importer.SplitList(row.Get("Additional Authors"), ",")...)
	if rec.Year = importer.Year(row.Get("Year Published")); rec.Year == 0 {
		rec.Year = importer.Year(row.Get("Original Publication Year"))
	}

	switch v := row.Get("My Rating"); v {
	case "", "0":
	case "1", "2", "3", "4", "5":
		rec.Rating = library.Rating(v[0] - '0')
	default:
		problems = append(problems, fmt.Sprintf("ignored rating %q: not a whole number from 0 to 5", v))
	}

	var err error
	rec.FinishedOn, err = importer.Date("Date Read", row.Get("Date Read"), dateLayouts...)
	note(err)
	rec.AddedOn, err = importer.Date("Date Added", row.Get("Date Added"), dateLayouts...)
	note(err)

	// The exclusive shelf is the status; any other shelf, exclusive or
	// not, becomes a shelf.
	exclusive := row.Get("Exclusive Shelf")
	rec.Status = statuses[strings.ToLower(exclusive)]
	for _, s := range importer.SplitList(exclusive+","+row.Get("Bookshelves"), ",") {
		if _, ok := statuses[strings.ToLower(s)]; !ok {
			rec.Shelves = append(rec.Shelves, s)
		}
	}
	return rec, true, problems
}

// unwrap removes the ="..." Goodreads puts around ISBNs to keep
// spreadsheets from reading them as numbers.
func unwrap(s string) string {
	if strings.HasPrefix(s, `="`) && strings.HasSuffix(s, `"`) && len(s) >= 3 {
		s = s[2 : len(s)-1]
	}
	return strings.TrimSpace(s)
}

// reviewText turns the <br/> line breaks Goodreads exports in reviews
// back into newlines.
func reviewText(s string) string {
	return strings.NewReplacer("<br/>", "\n", "<br />", "\n", "<br>", "\n").Replace(s)
}
