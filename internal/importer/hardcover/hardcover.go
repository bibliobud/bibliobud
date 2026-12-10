// Package hardcover parses Hardcover's library CSV export
// (hardcover.app, Settings → Export). The mapping is in "Import" in
// docs/design.md.
//
// Only a small real export has been seen. The separators between several
// authors, lists or tags, and the status names other than "Read", are
// not confirmed, so parsing is lenient: lists split on "," or ";", and
// statuses match ignoring case, spaces, "_" and "-".
package hardcover

import (
	"fmt"
	"io"
	"strings"

	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/importer"
	"github.com/bibliobud/bibliobud/internal/library"
)

// Source is the Hardcover import source.
var Source = importer.Source{
	Name:       "hardcover",
	Label:      "Hardcover",
	BookSource: books.SourceHardcover,
	Parse:      Parse,
}

// PausedShelf is the shelf a paused book goes on, besides status reading.
const PausedShelf = "Paused"

const listSeps = ",;"

// status is how one Hardcover status imports.
type status struct {
	status library.Status
	shelf  string // an extra shelf, or ""
	skip   bool
}

// statuses is keyed by the status folded with statusKey.
var statuses = map[string]status{
	"wanttoread":       {status: library.StatusWanted},
	"currentlyreading": {status: library.StatusReading},
	"read":             {status: library.StatusRead},
	"paused":           {status: library.StatusReading, shelf: PausedShelf},
	"didnotfinish":     {status: library.StatusDNF},
	"ignored":          {skip: true},
}

func statusKey(s string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '_' || r == '-' {
			return -1
		}
		return r
	}, strings.ToLower(s))
}

// Parse reads a Hardcover CSV export.
func Parse(r io.Reader) ([]importer.Record, []importer.RowError, error) {
	t, err := importer.OpenTable(r, "Title", "Author", "Status", "ISBN 10", "ISBN 13")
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
		ISBN13:    row.Get("ISBN 13"),
		ISBN10:    row.Get("ISBN 10"),
		Title:     row.Get("Title"),
		Authors:   importer.SplitList(row.Get("Author"), listSeps),
		Publisher: row.Get("Publisher"),
		Year:      importer.Year(row.Get("Publish Date")),
		Pages:     importer.Count(row.Get("Pages")),
		Notes:     importer.Notes(row.Get("Private Notes"), row.Get("Review")),
		Shelves:   importer.SplitList(row.Get("Lists"), listSeps),
		Tags:      importer.SplitList(row.Get("Tags"), listSeps),
		Owned:     isTrue(row.Get("Owned")),
		Format:    importer.Format(row.Get("Binding"), row.Get("Media")),
	}

	if v := row.Get("Status"); v != "" {
		st, ok := statuses[statusKey(v)]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("ignored status %q: not a known Hardcover status", v))
		case st.skip:
			rec.Skip = "status " + v
		default:
			rec.Status = st.status
			if st.shelf != "" {
				rec.Shelves = append(rec.Shelves, st.shelf)
			}
		}
	}

	var err error
	rec.Rating, err = importer.Rating(row.Get("Rating"))
	note(err)
	rec.StartedOn, err = importer.Date("Date Started", row.Get("Date Started"), "2006-01-02")
	note(err)
	rec.FinishedOn, err = importer.Date("Date Finished", row.Get("Date Finished"), "2006-01-02")
	note(err)
	rec.AddedOn, err = importer.Date("Date Added", row.Get("Date Added"), "2006-01-02")
	note(err)
	if rec.Skip != "" {
		problems = nil // not imported, so nothing to fix
	}
	return rec, true, problems
}

func isTrue(s string) bool {
	switch strings.ToLower(s) {
	case "true", "yes", "1":
		return true
	}
	return false
}
