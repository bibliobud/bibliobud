package importer

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// Table reads a CSV export with a header row. Columns are found by name,
// so their order doesn't matter and extra columns are ignored.
type Table struct {
	r      *csv.Reader
	cols   map[string]int
	fields int // how many fields the header has
	row    int
}

// Row is one data row of a Table.
type Row struct {
	Num  int // spreadsheet row number: the header is row 1
	cols map[string]int
	rec  []string
}

// OpenTable reads the header of a CSV export. It returns a *FormatError
// if the file isn't CSV or lacks one of the required columns.
func OpenTable(r io.Reader, required ...string) (*Table, error) {
	br := bufio.NewReader(r)
	if b, err := br.Peek(3); err == nil && string(b) == "\xef\xbb\xbf" {
		br.Discard(3)
	}
	cr := csv.NewReader(br)
	cr.FieldsPerRecord = -1 // Rows checks for short rows, so that one doesn't fail the file
	cr.LazyQuotes = true    // a stray quote in a title or review doesn't fail the file either
	header, err := cr.Read()
	if errors.Is(err, io.EOF) {
		return nil, &FormatError{"the file is empty"}
	}
	if err != nil {
		return nil, csvError(err)
	}
	t := &Table{r: cr, cols: map[string]int{}, fields: len(header), row: 1}
	for i, name := range header {
		name = strings.TrimSpace(name)
		if _, dup := t.cols[name]; !dup {
			t.cols[name] = i
		}
	}
	var missing []string
	for _, c := range required {
		if _, ok := t.cols[c]; !ok {
			missing = append(missing, strconv.Quote(c))
		}
	}
	if len(missing) > 0 {
		return nil, &FormatError{"the file is missing the column(s) " + strings.Join(missing, ", ") +
			"; is it an export from the chosen service?"}
	}
	return t, nil
}

// Next returns the next data row, or io.EOF after the last. It returns a
// *FormatError for malformed CSV or a file over MaxRows rows. Blank lines
// are skipped.
func (t *Table) Next() (Row, error) {
	rec, err := t.r.Read()
	if errors.Is(err, io.EOF) {
		return Row{}, io.EOF
	}
	if err != nil {
		return Row{}, csvError(err)
	}
	t.row++
	if t.row-1 > MaxRows {
		return Row{}, &FormatError{fmt.Sprintf("the file has more than %d rows; split it and import each part", MaxRows)}
	}
	return Row{Num: t.row, cols: t.cols, rec: rec}, nil
}

// Get returns the trimmed value of a column, or "" if the row or the
// header lacks it. Invalid UTF-8 is dropped.
func (r Row) Get(col string) string {
	i, ok := r.cols[col]
	if !ok || i >= len(r.rec) {
		return ""
	}
	return strings.TrimSpace(strings.ToValidUTF8(r.rec[i], ""))
}

// Rows reads every data row of t, calling fn for each. fn returns the
// row's record, whether to keep it, and any problems with the row. Rows
// collects them into a ParseFunc's results.
//
// A row with fewer fields than the header is returned as an Invalid
// record without calling fn. The usual cause is a file cut off part-way,
// so the row's last value may be only half there.
func (t *Table) Rows(fn func(Row) (Record, bool, []string)) ([]Record, []RowError, error) {
	var recs []Record
	var errs []RowError
	for {
		row, err := t.Next()
		if errors.Is(err, io.EOF) {
			return recs, errs, nil
		}
		if err != nil {
			return nil, nil, err
		}
		if len(row.rec) < t.fields {
			recs = append(recs, Record{Row: row.Num, Invalid: fmt.Sprintf(
				"not imported: the row has %d of %d columns; the file may be cut off, so export it again", len(row.rec), t.fields)})
			continue
		}
		rec, keep, problems := fn(row)
		for _, p := range problems {
			errs = append(errs, RowError{row.Num, p})
		}
		if keep {
			rec.Row = row.Num
			recs = append(recs, rec)
		}
	}
}

// SplitList splits s on any of the separator characters, trims each
// part, and drops empty parts and repeats (ignoring case).
func SplitList(s, seps string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(seps, r) }) {
		p = strings.TrimSpace(p)
		k := strings.ToLower(p)
		if p == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, p)
	}
	return out
}

// Rating turns a star rating into whole stars 1–5, rounding halves up
// (4.5 is 5, 0.5 is 1). "" and 0 mean unrated and give 0.
func Rating(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || f < 0 || f > 5 {
		return 0, fmt.Errorf("ignored rating %q: not a number from 0 to 5", s)
	}
	if f == 0 {
		return 0, nil
	}
	return max(1, int(math.Floor(f+0.5))), nil
}

// Date parses s with the first matching layout and returns it as
// YYYY-MM-DD. A value longer than a layout is also tried cut to the
// layout's length, so "2024-03-01T10:00:00Z" works with time.DateOnly.
// "" gives "".
func Date(field, s string, layouts ...string) (string, error) {
	if s == "" {
		return "", nil
	}
	for _, l := range layouts {
		for _, v := range []string{s, s[:min(len(s), len(l))]} {
			if t, err := time.Parse(l, v); err == nil {
				return t.Format(time.DateOnly), nil
			}
		}
	}
	return "", fmt.Errorf("ignored %s %q: not a date", field, s)
}

// Year returns the first four-digit number in s, or 0.
func Year(s string) int {
	run := 0
	for i, r := range s {
		if r >= '0' && r <= '9' {
			run++
			if run == 4 && (i+1 == len(s) || s[i+1] < '0' || s[i+1] > '9') {
				y, _ := strconv.Atoi(s[i-3 : i+1])
				return y
			}
			continue
		}
		run = 0
	}
	return 0
}

// Count parses a whole number such as a page count; anything else, or a
// negative number, gives 0.
func Count(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// Format maps a binding or media description ("Mass Market Paperback",
// "Kindle Edition", "Audible Audio") to a copy format, or "" when it
// doesn't say. The first value that says wins.
func Format(values ...string) string {
	for _, v := range values {
		v = strings.ToLower(v)
		switch {
		case v == "":
		case strings.Contains(v, "audio"):
			return "audiobook"
		case strings.Contains(v, "kindle"), strings.Contains(v, "ebook"), strings.Contains(v, "e-book"),
			strings.Contains(v, "nook"), strings.Contains(v, "digital"):
			return "ebook"
		case strings.Contains(v, "hardcover"), strings.Contains(v, "hardback"), strings.Contains(v, "library binding"):
			return "hardcover"
		case strings.Contains(v, "paperback"), strings.Contains(v, "mass market"), strings.Contains(v, "softcover"):
			return "paperback"
		}
	}
	return ""
}

// Notes joins the non-empty parts with a blank line between them.
func Notes(parts ...string) string {
	var keep []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			keep = append(keep, p)
		}
	}
	return strings.Join(keep, "\n\n")
}

// csvError turns a CSV syntax error into a *FormatError. Read errors,
// such as an upload over its size limit, pass through unchanged.
func csvError(err error) error {
	var pe *csv.ParseError
	if errors.As(err, &pe) {
		return &FormatError{"the file is not valid CSV: " + err.Error()}
	}
	return err
}
