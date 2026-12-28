package library

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// twoReadersWithReadings is twoReaders with two readings for each of them.
func twoReadersWithReadings(t *testing.T) (s *Service, me, they, bookID int64) {
	t.Helper()
	s, _, me, they, bookID, _ = twoReaders(t)
	addReadings(t, s, me, bookID, ReadingDates{"2020-01-01", "2020-02-01"}, ReadingDates{"2022-01-01", "2022-02-01"})
	addReadings(t, s, they, bookID, ReadingDates{"2021-01-01", "2021-02-01"}, ReadingDates{"2023-01-01", "2023-02-01"})
	return s, me, they, bookID
}

func addReadings(t *testing.T, s *Service, uid, bookID int64, dates ...ReadingDates) {
	t.Helper()
	for _, d := range dates {
		if _, err := s.AddReading(t.Context(), uid, bookID, d); err != nil {
			t.Fatal(err)
		}
	}
}

// readings lists a user's readings of a book, "start/finish", in order.
func readings(t *testing.T, s *Service, uid, bookID int64) []string {
	t.Helper()
	d, err := s.Get(t.Context(), uid, bookID)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, r := range d.Readings {
		out = append(out, r.StartedOn+"/"+r.FinishedOn)
	}
	return out
}

func wantReadings(t *testing.T, s *Service, uid, bookID int64, want ...string) {
	t.Helper()
	if got := readings(t, s, uid, bookID); !slices.Equal(got, want) {
		t.Errorf("readings = %q, want %q", got, want)
	}
}

func TestReadings(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	book := insertBook(t, db, "Dune")

	// The first reading puts the book in the library, without a status.
	first := must[Reading](t)(s.AddReading(ctx, uid, book, ReadingDates{"2024-01-02", "2024-02-01"}))
	addReadings(t, s, uid, book,
		ReadingDates{},                           // no dates: last
		ReadingDates{StartedOn: "2025-05-05"},    // by its start date
		ReadingDates{"2019-01-01", "2024-02-01"}, // a tie: the one added last comes first
		ReadingDates{FinishedOn: "2023-04-02"},   // no start date
		ReadingDates{"2024-12-31", "2024-12-01"}) // finished before it was started
	wantReadings(t, s, uid, book, "2025-05-05/", "2024-12-31/2024-12-01", "2019-01-01/2024-02-01",
		"2024-01-02/2024-02-01", "/2023-04-02", "/")
	entries, _, err := s.List(ctx, uid, ListOptions{})
	if err != nil || len(entries) != 1 || entries[0].Status != StatusNone ||
		entries[0].StartedOn != "2025-05-05" || entries[0].FinishedOn != "" {
		t.Errorf("List = %+v, %v; want one entry with the newest reading's dates", entries, err)
	}

	r, err := s.UpdateReading(ctx, uid, first.ID, ReadingDates{StartedOn: "2026-01-01"})
	if err != nil || r != (Reading{first.ID, first.WorkID, ReadingDates{StartedOn: "2026-01-01"}}) {
		t.Errorf("UpdateReading = %+v, %v", r, err)
	}
	if err := s.DeleteReading(ctx, uid, first.ID); err != nil {
		t.Fatal(err)
	}
	wantReadings(t, s, uid, book, "2025-05-05/", "2024-12-31/2024-12-01", "2019-01-01/2024-02-01", "/2023-04-02", "/")

	bad := ReadingDates{StartedOn: "2024-02-30"}
	if _, err := s.AddReading(ctx, uid, book, bad); !isField(err, "started_on") {
		t.Errorf("add a bad date: %v", err)
	}
	if _, err := s.UpdateReading(ctx, uid, first.ID+1, ReadingDates{FinishedOn: "x"}); !isField(err, "finished_on") {
		t.Errorf("update with a bad date: %v", err)
	}
	if _, err := s.AddReading(ctx, uid, 999, ReadingDates{}); !errors.Is(err, ErrBookNotFound) {
		t.Errorf("add to no such book: %v", err)
	}
	if _, err := s.UpdateReading(ctx, uid, first.ID, ReadingDates{}); !errors.Is(err, ErrReadingNotFound) {
		t.Errorf("update a deleted reading: %v", err)
	}
	if err := s.DeleteReading(ctx, uid, first.ID); !errors.Is(err, ErrReadingNotFound) {
		t.Errorf("delete it again: %v", err)
	}
}

// The dates of a Patch are the newest reading's.
// A form can be sent twice. Only times without dates can repeat.
func TestAddReadingTwice(t *testing.T) {
	s, db, uid := newRegroupService(t)
	book := insertBook(t, db, "Dune")
	for range 2 {
		addReadings(t, s, uid, book, ReadingDates{"2024-01-02", "2024-02-01"}, ReadingDates{"2024-01-02", ""}, ReadingDates{})
	}
	wantReadings(t, s, uid, book, "2024-01-02/2024-02-01", "2024-01-02/", "/", "/")
}

func TestUpdateNewestReading(t *testing.T) {
	s, db, uid := newService(t)
	book := insertBook(t, db, "Dune")
	update := func(p Patch) Entry {
		t.Helper()
		e, _, err := s.Update(t.Context(), uid, book, p)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	// A form without dates sends them empty: that isn't a reading.
	update(Patch{Status: ptr(StatusWanted), StartedOn: ptr(""), FinishedOn: ptr("")})
	wantReadings(t, s, uid, book)
	update(Patch{StartedOn: ptr("2024-01-01")})
	wantReadings(t, s, uid, book, "2024-01-01/")
	addReadings(t, s, uid, book, ReadingDates{"2023-01-01", "2023-02-01"})
	update(Patch{FinishedOn: ptr("2024-02-01")})
	wantReadings(t, s, uid, book, "2024-01-01/2024-02-01", "2023-01-01/2023-02-01")
	update(Patch{Status: ptr(StatusRead)})
	wantReadings(t, s, uid, book, "2024-01-01/2024-02-01", "2023-01-01/2023-02-01")
	// When that makes another one the newest, the entry shows its dates.
	if e := update(Patch{StartedOn: ptr("2001-01-01"), FinishedOn: ptr("2001-02-01")}); e.StartedOn != "2023-01-01" {
		t.Errorf("entry = %+v, want the 2023 reading's dates", e)
	}
}

func TestReadAgain(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status Status
		have   []ReadingDates
		want   []string
		after  Status
	}{
		{"with an earlier time", StatusRead, []ReadingDates{{"2020-01-01", "2020-02-01"}},
			[]string{"2026-12-27/", "2020-01-01/2020-02-01"}, StatusReading},
		{"started again today already", StatusRead, []ReadingDates{{"2020-01-01", "2020-02-01"}, {"2026-12-27", ""}},
			[]string{"2026-12-27/", "2020-01-01/2020-02-01"}, StatusReading},
		{"nothing recorded", StatusRead, nil, []string{"2026-12-27/", "/"}, StatusReading},
		{"given up before", StatusDNF, []ReadingDates{{"2020-01-01", ""}}, []string{"2026-12-27/", "2020-01-01/"}, StatusReading},
		{"reading it already", StatusReading, []ReadingDates{{"2026-12-01", ""}}, []string{"2026-12-01/"}, StatusReading},
		{"changed on another page", StatusWanted, []ReadingDates{{"2020-01-01", "2020-02-01"}},
			[]string{"2026-12-27/", "2020-01-01/2020-02-01"}, StatusReading},
		{"status cleared on another page", StatusNone, nil, []string{"2026-12-27/"}, StatusReading},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, db, uid := newRegroupService(t)
			book := insertBook(t, db, "Dune")
			if _, _, err := s.Update(t.Context(), uid, book, Patch{Status: &tt.status, Rating: ptr(Rating(4))}); err != nil {
				t.Fatal(err)
			}
			addReadings(t, s, uid, book, tt.have...)
			for range 2 { // pressed twice
				if err := s.ReadAgain(t.Context(), uid, book); err != nil {
					t.Fatal(err)
				}
				wantReadings(t, s, uid, book, tt.want...)
				if e := must[Detail](t)(s.Get(t.Context(), uid, book)); e.Status != tt.after || e.Rating != 4 {
					t.Errorf("entry = %+v, want status %q and the rating kept", e.Entry, tt.after)
				}
			}
		})
	}
	s, db, uid := newRegroupService(t)
	if err := s.ReadAgain(t.Context(), uid, insertBook(t, db, "Dune")); !errors.Is(err, ErrNotInLibrary) {
		t.Errorf("not in the library: %v", err)
	}
	if err := s.ReadAgain(t.Context(), uid, 999); !errors.Is(err, ErrBookNotFound) && !errors.Is(err, ErrNotInLibrary) {
		t.Errorf("no such book: %v", err)
	}
}

// Nothing I do to a book changes what someone else recorded about it, or
// puts it in my export.
func TestReadingsOfTwoPeople(t *testing.T) {
	s, me, they, book := twoReadersWithReadings(t)
	ctx := t.Context()
	theirs := must[Detail](t)(s.Get(ctx, they, book))
	unchanged := theirsUnchanged(t, s, they)
	wantReadings(t, s, me, book, "2022-01-01/2022-02-01", "2020-01-01/2020-02-01")
	wantReadings(t, s, they, book, "2023-01-01/2023-02-01", "2021-01-01/2021-02-01")

	for _, r := range theirs.Readings {
		if _, err := s.UpdateReading(ctx, me, r.ID, ReadingDates{}); !errors.Is(err, ErrReadingNotFound) {
			t.Errorf("updating someone else's reading: %v", err)
		}
		if err := s.DeleteReading(ctx, me, r.ID); !errors.Is(err, ErrReadingNotFound) {
			t.Errorf("deleting someone else's reading: %v", err)
		}
	}
	unchanged("a refused edit")

	ex := must[Export](t)(s.Export(ctx, me))
	if len(ex.Entries) != 1 || !reflect.DeepEqual(ex.Entries[0], must[Detail](t)(s.Get(ctx, me, book))) {
		t.Errorf("my export = %+v, want only my entry, as Get shows it", ex.Entries)
	}
	entries, _, err := s.List(ctx, me, ListOptions{})
	if err != nil || len(entries) != 1 || entries[0].FinishedOn != "2022-02-01" {
		t.Errorf("my list = %+v, %v; want my newest reading's dates", entries, err)
	}

	mine := must[Reading](t)(s.AddReading(ctx, me, book, ReadingDates{StartedOn: "2025-01-01"}))
	unchanged("adding")
	must[Reading](t)(s.UpdateReading(ctx, me, mine.ID, ReadingDates{StartedOn: "2025-01-02"}))
	unchanged("updating")
	if _, _, err := s.Update(ctx, me, book, Patch{FinishedOn: ptr("2025-02-02")}); err != nil {
		t.Fatal(err)
	}
	unchanged("setting the newest reading's date")
	// Their dates in my file are a reading of mine.
	must[Imported](t)(s.Import(ctx, me, book, ImportEntry{Reading: ReadingDates{StartedOn: "2023-01-01"}, ReadCount: 6}))
	unchanged("importing")
	wantReadings(t, s, me, book, "2025-01-02/2025-02-02", "2023-01-01/", "2022-01-01/2022-02-01", "2020-01-01/2020-02-01", "/", "/")
	if err := s.DeleteReading(ctx, me, mine.ID); err != nil {
		t.Fatal(err)
	}
	unchanged("deleting")
	if err := s.ReadAgain(ctx, me, book); err != nil {
		t.Fatal(err)
	}
	unchanged("reading it again")
	if err := s.Remove(ctx, me, book); err != nil {
		t.Fatal(err)
	}
	unchanged("removing the book")
}

func TestImportReadings(t *testing.T) {
	for _, tt := range []struct {
		name string
		have []ReadingDates
		in   ImportEntry
		want []string
		kept string
	}{
		{name: "new", in: ImportEntry{Reading: ReadingDates{"2024-01-01", "2024-02-01"}},
			want: []string{"2024-01-01/2024-02-01"}},
		{name: "no dates", want: []string{}},
		{name: "another time", have: []ReadingDates{{"2020-01-01", "2020-02-01"}},
			in:   ImportEntry{Reading: ReadingDates{"2024-01-01", "2024-02-01"}},
			want: []string{"2024-01-01/2024-02-01", "2020-01-01/2020-02-01"}},
		{name: "finished since", have: []ReadingDates{{"2024-01-01", ""}},
			in:   ImportEntry{Reading: ReadingDates{"2024-01-01", "2024-02-01"}},
			want: []string{"2024-01-01/2024-02-01"}},
		{name: "the file knows less", have: []ReadingDates{{"2024-01-01", "2024-02-01"}},
			in:   ImportEntry{Reading: ReadingDates{"", "2024-02-01"}},
			want: []string{"2024-01-01/2024-02-01"}},
		{name: "finish corrected by hand", have: []ReadingDates{{"2024-01-01", "2024-02-03"}},
			in:   ImportEntry{Reading: ReadingDates{"2024-01-01", "2024-02-01"}},
			want: []string{"2024-01-01/2024-02-03"}, kept: "finish date 1 February 2024 (kept 3 February 2024)"},
		{name: "start corrected by hand", have: []ReadingDates{{"2024-01-03", "2024-02-01"}},
			in:   ImportEntry{Reading: ReadingDates{"2024-01-01", "2024-02-01"}},
			want: []string{"2024-01-03/2024-02-01"}, kept: "start date 1 January 2024 (kept 3 January 2024)"},
		{name: "a better match than the one that differs",
			have: []ReadingDates{{"2024-01-01", ""}, {"2024-01-01", "2024-03-01"}},
			in:   ImportEntry{Reading: ReadingDates{"2024-01-01", "2024-02-01"}},
			want: []string{"2024-01-01/2024-03-01", "2024-01-01/2024-02-01"}},
		{name: "two that could be it", have: []ReadingDates{{"2024-03-01", ""}, {"", "2024-02-01"}},
			in:   ImportEntry{Reading: ReadingDates{"2024-03-01", "2024-02-01"}},
			want: []string{"/2024-02-01", "2024-03-01/2024-02-01"}},
		{name: "dates for a reading without", have: []ReadingDates{{}, {"2020-01-01", ""}},
			in:   ImportEntry{Reading: ReadingDates{"2024-01-01", "2024-02-01"}},
			want: []string{"2024-01-01/2024-02-01", "2020-01-01/"}},
		{name: "a count and the last date", in: ImportEntry{Reading: ReadingDates{FinishedOn: "2023-04-02"}, ReadCount: 3},
			want: []string{"/2023-04-02", "/", "/"}},
		{name: "a count that is reached", have: []ReadingDates{{"2020-01-01", ""}, {"2021-01-01", ""}},
			in: ImportEntry{ReadCount: 2}, want: []string{"2021-01-01/", "2020-01-01/"}},
		{name: "read once, without a date", in: ImportEntry{ReadCount: 1}, want: []string{}},
		{name: "read once, corrected by hand", have: []ReadingDates{{"", "2023-04-05"}},
			in:   ImportEntry{Reading: ReadingDates{FinishedOn: "2023-04-02"}, ReadCount: 1},
			want: []string{"/2023-04-05"}, kept: "finish date 2 April 2023"},
		{name: "read once more", have: []ReadingDates{{"", "2023-04-05"}},
			in:   ImportEntry{Reading: ReadingDates{FinishedOn: "2024-04-02"}, ReadCount: 2},
			want: []string{"/2024-04-02", "/2023-04-05"}},
		{name: "another edition, read once", have: []ReadingDates{{"", "2023-04-05"}},
			in:   ImportEntry{Reading: ReadingDates{FinishedOn: "2024-04-02"}, ReadCount: 1, FillOnly: true},
			want: []string{"/2024-04-02", "/2023-04-05"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, db, uid := newService(t)
			book := insertBook(t, db, "Dune")
			addReadings(t, s, uid, book, tt.have...)
			for range 2 { // the same file again changes nothing
				got, err := s.Import(t.Context(), uid, book, tt.in)
				if err != nil || got.KeptDate != tt.kept {
					t.Errorf("Import = %+v, %v; want kept date %q", got, err, tt.kept)
				}
				wantReadings(t, s, uid, book, tt.want...)
			}
		})
	}
	s, db, uid := newService(t)
	book := insertBook(t, db, "Dune")
	if _, err := s.Import(t.Context(), uid, book, ImportEntry{Reading: ReadingDates{StartedOn: "x"}}); !isField(err, "started_on") {
		t.Errorf("a bad date: %v", err)
	}
}

// Joining two entries keeps every reading, and joins two that describe the
// same time. Separating them leaves the readings with the edition shown.
func TestJoinReadings(t *testing.T) {
	s, db, uid := newRegroupService(t)
	hard, paper := insertBook(t, db, "Weyward"), insertBook(t, db, "Weyward: A Novel")
	record(t, s, uid, hard, "h", Patch{Status: ptr(StatusRead)})
	record(t, s, uid, paper, "p", Patch{Status: ptr(StatusRead)})
	addReadings(t, s, uid, hard, ReadingDates{"2020-01-01", ""}, ReadingDates{"2022-01-01", "2022-02-01"}, ReadingDates{})
	addReadings(t, s, uid, paper,
		ReadingDates{"2020-01-01", "2020-02-01"}, // fills the blank
		ReadingDates{"2022-01-01", "2022-03-01"}, // another finish date: both stay
		ReadingDates{"2024-01-01", ""},
		ReadingDates{})
	want := []string{"2024-01-01/", "2022-01-01/2022-03-01", "2022-01-01/2022-02-01", "2020-01-01/2020-02-01", "/", "/"}
	for range 2 {
		if err := s.JoinWorks(t.Context(), paper, hard, nil); err != nil {
			t.Fatal(err)
		}
		wantReadings(t, s, uid, hard, want...)
	}
	if d := must[Detail](t)(s.Get(t.Context(), uid, hard)); strings.Contains(d.Notes, "20") {
		t.Errorf("notes = %q, want no dates in them", d.Notes)
	}

	if err := s.MoveEdition(t.Context(), uid, owner, paper, 0); err != nil {
		t.Fatal(err)
	}
	wantReadings(t, s, uid, hard, want...)
	wantReadings(t, s, uid, paper)
	if n := count(t, db, `SELECT count(*) FROM readings`); n != len(want) {
		t.Errorf("%d readings are stored, want %d", n, len(want))
	}
	// Moving the edition shown takes them along.
	if err := s.JoinWorks(t.Context(), paper, hard, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveEdition(t.Context(), uid, owner, hard, 0); err != nil {
		t.Fatal(err)
	}
	wantReadings(t, s, uid, hard, want...)
	wantReadings(t, s, uid, paper)
}
