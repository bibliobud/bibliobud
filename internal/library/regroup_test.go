package library

import (
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
)

const owner, notOwner = true, false

func work(t *testing.T, db *sql.DB, bookID int64) int64 {
	t.Helper()
	w, err := workOf(t.Context(), db, bookID)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// newRegroupService has a fixed day, 2026-12-27, for the notes of a join.
func newRegroupService(t *testing.T) (*Service, *sql.DB, int64) {
	s, db, uid := newService(t)
	s.now = func() time.Time { return time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC) }
	return s, db, uid
}

// record gives a user an entry with all of its details, a copy, a shelf and
// a tag, the last three named after the book.
func record(t *testing.T, s *Service, uid, bookID int64, name string, p Patch) {
	t.Helper()
	if _, err := s.Import(t.Context(), uid, bookID, ImportEntry{
		Patch: p, Shelves: []string{"all", name}, Tags: []string{name}, Copy: &CopyInput{Notes: name},
	}); err != nil {
		t.Fatal(err)
	}
}

// describe shows a user's entry for a book on one line, or "none".
func describe(t *testing.T, s *Service, uid, bookID int64) string {
	t.Helper()
	d, err := s.Get(t.Context(), uid, bookID)
	if errors.Is(err, ErrNotInLibrary) {
		return "none"
	}
	if err != nil {
		t.Fatal(err)
	}
	var parts []string
	for _, r := range d.Readings {
		parts = append(parts, fmt.Sprintf("reading %s to %s", r.StartedOn, r.FinishedOn))
	}
	for _, c := range d.Copies {
		parts = append(parts, fmt.Sprintf("copy of %d", c.BookID))
	}
	for _, r := range d.Shelves {
		parts = append(parts, "shelf "+r.Name)
	}
	for _, r := range d.Tags {
		parts = append(parts, "tag "+r.Name)
	}
	return fmt.Sprintf("shows %d: %s %v %q; %s", d.Book.ID, d.Status, d.Rating, d.Notes,
		strings.Join(parts, ", "))
}

func wantEntry(t *testing.T, s *Service, uid, bookID int64, want string) {
	t.Helper()
	if got := describe(t, s, uid, bookID); got != want {
		t.Errorf("user %d, book %d:\n got %s\nwant %s", uid, bookID, got, want)
	}
}

// Joining two works, for people with either, both or neither, and moving
// the edition out again.
func TestJoinAndMoveBack(t *testing.T) {
	s, db, both := newRegroupService(t)
	ctx := t.Context()
	hard, paper := insertBook(t, db, "Weyward"), insertBook(t, db, "Weyward: A Novel")
	var onlyHard, onlyPaper, tracks, neither int64
	for _, id := range []*int64{&onlyHard, &onlyPaper, &tracks, &neither} {
		u, _ := authtest.Login(t, db)
		*id = u.ID
	}
	record(t, s, both, hard, "h", Patch{Status: ptr(StatusRead), Rating: ptr(Rating(4)), Notes: ptr("loved it")})
	record(t, s, both, paper, "p", Patch{Status: ptr(StatusWanted), Rating: ptr(Rating(3)), Notes: ptr("for the train")})
	must[Reading](t)(s.AddReading(ctx, both, paper, ReadingDates{StartedOn: "2024-01-02"}))
	record(t, s, onlyHard, hard, "h", Patch{Rating: ptr(Rating(5))})
	record(t, s, onlyPaper, paper, "p", Patch{Status: ptr(StatusReading), Notes: ptr("mine")})
	if _, _, err := s.Update(ctx, tracks, paper, Patch{Status: ptr(StatusWanted)}); err != nil {
		t.Fatal(err)
	}
	gone := work(t, db, paper)

	if err := s.JoinWorks(ctx, paper, hard, nil); err != nil {
		t.Fatal(err)
	}
	joined := fmt.Sprintf("shows %d: read 4 %q; reading 2024-01-02 to , copy of %d, copy of %d, shelf all, shelf h, shelf p, tag h, tag p",
		hard, "loved it\n\nfor the train\n\nJoined on 2026-12-27 from Weyward: A Novel: status want to read, rating 3.", hard, paper)
	mine := fmt.Sprintf("shows %d: reading 0 %q; copy of %d, shelf all, shelf p, tag p", paper, "mine", paper)
	wanted := fmt.Sprintf("shows %d: wanted 0 %q; ", paper, "")
	five := fmt.Sprintf("shows %d:  5 %q; copy of %d, shelf all, shelf h, tag h", hard, "", hard)
	for _, book := range []int64{hard, paper} { // either edition finds the one entry
		wantEntry(t, s, both, book, joined)
		wantEntry(t, s, onlyHard, book, five)
		wantEntry(t, s, onlyPaper, book, mine)
		wantEntry(t, s, tracks, book, wanted)
		wantEntry(t, s, neither, book, "none")
	}
	if n := count(t, db, `SELECT count(*) FROM works WHERE id = $1`, gone); n != 0 {
		t.Error("the emptied work is still there")
	}

	// Back out: copies and single entries go with the edition. The person
	// who had both keeps the joined details on the edition their entry
	// shows, and a plain entry for the other copy.
	if err := s.MoveEdition(ctx, both, owner, paper, 0); err != nil {
		t.Fatal(err)
	}
	if work(t, db, paper) == work(t, db, hard) {
		t.Fatal("the paperback didn't move")
	}
	wantEntry(t, s, both, hard, strings.Replace(joined, fmt.Sprintf(", copy of %d", paper), "", 1))
	wantEntry(t, s, both, paper, fmt.Sprintf("shows %d:  0 %q; copy of %d", paper, "", paper))
	wantEntry(t, s, onlyHard, hard, five)
	wantEntry(t, s, onlyHard, paper, "none")
	wantEntry(t, s, onlyPaper, paper, mine)
	wantEntry(t, s, onlyPaper, hard, "none")
	wantEntry(t, s, tracks, paper, wanted)
	wantEntry(t, s, tracks, hard, "none")
	if n := count(t, db, `SELECT count(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Errorf("%d broken links", n)
	}
}

// Moving the edition an entry shows takes the details, shelves and tags,
// and leaves a plain entry for the copies that stay.
func TestMoveShownEdition(t *testing.T) {
	s, db, uid := newRegroupService(t)
	ctx := t.Context()
	shown := insertBook(t, db, "A")
	second, third := addEdition(t, db, shown, "A2"), addEdition(t, db, shown, "A3")
	record(t, s, uid, shown, "a", Patch{Status: ptr(StatusRead), Notes: ptr("n")})
	for _, id := range []int64{third, second} {
		if _, err := s.AddCopy(ctx, uid, id, CopyInput{}); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := s.Get(ctx, uid, shown)

	if err := s.MoveEdition(ctx, uid, owner, shown, 0); err != nil {
		t.Fatal(err)
	}
	wantEntry(t, s, uid, shown, fmt.Sprintf("shows %d: read 0 %q; copy of %d, shelf a, shelf all, tag a", shown, "n", shown))
	wantEntry(t, s, uid, second, fmt.Sprintf("shows %d:  0 %q; copy of %d, copy of %d", third, "", third, second))
	for _, id := range []int64{shown, second} {
		if d, _ := s.Get(ctx, uid, id); !d.AddedAt.Equal(before.AddedAt) {
			t.Errorf("book %d: added_at = %v, want %v", id, d.AddedAt, before.AddedAt)
		}
	}
}

// A copy that moves to a work the person already has joins that entry and
// changes nothing else.
func TestMoveCopyToExistingEntry(t *testing.T) {
	s, db, uid := newRegroupService(t)
	ctx := t.Context()
	a := insertBook(t, db, "A")
	a2 := addEdition(t, db, a, "A2")
	b := insertBook(t, db, "B")
	record(t, s, uid, a, "a", Patch{Rating: ptr(Rating(2))})
	record(t, s, uid, b, "b", Patch{Rating: ptr(Rating(5))})
	if _, err := s.AddCopy(ctx, uid, a2, CopyInput{}); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveEdition(ctx, uid, owner, a2, b); err != nil {
		t.Fatal(err)
	}
	wantEntry(t, s, uid, a, fmt.Sprintf("shows %d:  2 %q; copy of %d, shelf a, shelf all, tag a", a, "", a))
	wantEntry(t, s, uid, b, fmt.Sprintf("shows %d:  5 %q; copy of %d, copy of %d, shelf all, shelf b, tag b", b, "", b, a2))
}

func TestJoinEntries(t *testing.T) {
	early, late := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	entry := func(id int64, st Status, rating Rating, notes string, added time.Time) Entry {
		e := Entry{Status: st, Rating: rating, Notes: notes, AddedAt: added}
		e.Book.ID, e.Book.Title = id, fmt.Sprintf("T%d", id)
		if id == 2 {
			e.Book.ISBN13 = "9781250288974"
		}
		return e
	}
	for _, tt := range []struct {
		name                string
		target, moved, want Entry
	}{
		{"blanks are filled",
			entry(1, StatusRead, 0, "", late),
			entry(2, StatusNone, 3, "n", early),
			entry(1, StatusRead, 3, "n", early)},
		{"further along wins, whichever side",
			entry(1, StatusReading, 2, "", early),
			entry(2, StatusDNF, 4, "", late),
			entry(2, StatusDNF, 4, "Joined on 2026-12-27 from T1: status reading, rating 2.", early)},
		{"a tie keeps the target's",
			entry(1, StatusRead, 4.5, "same", early),
			entry(2, StatusRead, 3.5, "same", late),
			entry(1, StatusRead, 4.5, "same\n\nJoined on 2026-12-27 from T2 (ISBN 9781250288974): rating 3.5.", early)},
		{"equal values leave no line",
			entry(1, StatusRead, 5, "a", early),
			entry(2, StatusRead, 5, "b", early),
			entry(1, StatusRead, 5, "a\n\nb", early)},
	} {
		got := joinEntries(tt.target, tt.moved, "2026-12-27")
		if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", tt.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", tt.name, got, tt.want)
		}
	}
	// The order of the statuses.
	for i, further := range progress {
		for _, less := range progress[:i] {
			if got := joinEntries(Entry{Status: less}, Entry{Status: further}, "x"); got.Status != further {
				t.Errorf("%q and %q gives %q", less, further, got.Status)
			}
		}
	}
	if len(progress) != len(Statuses)+1 {
		t.Error("a status is missing from progress")
	}
}

func TestAddNotes(t *testing.T) {
	for _, tt := range [][3]string{
		{"", "", ""}, {"a", "", "a"}, {"", "a", "a"}, {"a", "a", "a"}, {"a", "b", "a\n\nb"},
		{"very good", "good", "very good\n\ngood"}, // not the same note
		{"a\n\nb\n\nc", "b", "a\n\nb\n\nc"}, {"a\n\nb", "a\n\nb", "a\n\nb"},
	} {
		if got := addNotes(tt[0], tt[1]); got != tt[2] {
			t.Errorf("addNotes(%q, %q) = %q, want %q", tt[0], tt[1], got, tt[2])
		}
	}
	// Joined notes may be longer than what a person can type.
	long := addNotes(strings.Repeat("a", MaxNotes), strings.Repeat("b", MaxNotes))
	s, db, uid := newRegroupService(t)
	a, b := insertBook(t, db, "A"), insertBook(t, db, "B")
	record(t, s, uid, a, "a", Patch{Notes: ptr(long[:MaxNotes])})
	record(t, s, uid, b, "b", Patch{Notes: ptr(long[MaxNotes+2:])})
	if err := s.JoinWorks(t.Context(), b, a, nil); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.Get(t.Context(), uid, a); d.Notes != long {
		t.Errorf("joined notes have %d characters, want %d", len(d.Notes), len(long))
	}
	// A form sends the notes back with a new rating: that has to work, and
	// an edit still has to fit.
	if e, _, err := s.Update(t.Context(), uid, a, Patch{Rating: ptr(Rating(3)), Notes: &long}); err != nil || e.Rating != 3 || e.Notes != long {
		t.Errorf("rating with unchanged long notes: rating %v, %v", e.Rating, err)
	}
	var ve *ValidationError
	if _, _, err := s.Update(t.Context(), uid, a, Patch{Notes: ptr(long + "!")}); !errors.As(err, &ve) {
		t.Errorf("edited long notes: %v, want a validation error", err)
	}
	other := insertBook(t, db, "C")
	if _, _, err := s.Update(t.Context(), uid, other, Patch{Notes: &long}); !errors.As(err, &ve) {
		t.Errorf("long notes on a new entry: %v, want a validation error", err)
	}
	if _, _, err := s.Update(t.Context(), uid, 999, Patch{Notes: &long}); !errors.Is(err, ErrBookNotFound) {
		t.Errorf("long notes, no such book: %v", err)
	}
}

// A join that is sent twice, or from an old page, changes nothing the
// second time, even when the emptied work's id belongs to a new book.
func TestRepeatedJoin(t *testing.T) {
	s, db, uid := newRegroupService(t)
	hard, paper := insertBook(t, db, "Weyward"), insertBook(t, db, "Weyward: A Novel")
	record(t, s, uid, hard, "h", Patch{Rating: ptr(Rating(4))})
	record(t, s, uid, paper, "p", Patch{Rating: ptr(Rating(3))})
	gone := work(t, db, paper)
	join := func() {
		t.Helper()
		if err := s.JoinWorks(t.Context(), paper, hard, nil); err != nil {
			t.Fatal(err)
		}
	}
	join()
	joined := describe(t, s, uid, hard)
	join()
	wantEntry(t, s, uid, hard, joined)

	added := insertBook(t, db, "Emma")
	record(t, s, uid, added, "e", Patch{Rating: ptr(Rating(5))})
	if work(t, db, added) != gone {
		t.Fatalf("the new book has work %d; this test needs it to reuse %d", work(t, db, added), gone)
	}
	before := describe(t, s, uid, added)
	join()
	wantEntry(t, s, uid, hard, joined)
	wantEntry(t, s, uid, added, before)
	if work(t, db, added) != gone {
		t.Error("the new book was joined too")
	}
}

// Importing the same file again after a join keeps what the join wrote.
func TestImportAfterJoin(t *testing.T) {
	s, db, uid := newRegroupService(t)
	hard, paper := insertBook(t, db, "H"), insertBook(t, db, "P")
	row := ImportEntry{Patch: Patch{Rating: ptr(Rating(4)), Notes: ptr("loved it")}}
	if _, err := s.Import(t.Context(), uid, hard, row); err != nil {
		t.Fatal(err)
	}
	record(t, s, uid, paper, "p", Patch{Rating: ptr(Rating(3)), Notes: ptr("for the train")})
	if err := s.JoinWorks(t.Context(), paper, hard, nil); err != nil {
		t.Fatal(err)
	}
	before := describe(t, s, uid, hard)
	if _, err := s.Import(t.Context(), uid, hard, row); err != nil {
		t.Fatal(err)
	}
	wantEntry(t, s, uid, hard, before)
	// Different notes still replace them.
	if _, err := s.Import(t.Context(), uid, hard, ImportEntry{Patch: Patch{Notes: ptr("new")}}); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.Get(t.Context(), uid, hard); d.Notes != "new" {
		t.Errorf("notes = %q, want the new ones", d.Notes)
	}
}

func TestMoveEditionRules(t *testing.T) {
	s, db, uid := newRegroupService(t)
	ctx := t.Context()
	other, _ := authtest.Login(t, db)
	grouped := insertBook(t, db, "G")
	grouped2 := addEdition(t, db, grouped, "G2")
	free, mine, theirs := insertBook(t, db, "Free"), insertBook(t, db, "Mine"), insertBook(t, db, "Theirs")
	add := func(user, book int64) {
		t.Helper()
		if _, _, err := s.Add(ctx, user, book); err != nil {
			t.Fatal(err)
		}
	}
	add(uid, mine)
	add(uid, theirs)
	add(other.ID, theirs)
	add(other.ID, grouped)
	target := work(t, db, grouped)
	for _, tt := range []struct {
		name    string
		isOwner bool
		book    int64
		to      int64
		want    error
	}{
		{"grouped", notOwner, grouped2, free, ErrOwnerOnly},
		{"grouped, to its own", notOwner, grouped2, 0, ErrOwnerOnly},
		{"in someone else's library", notOwner, theirs, grouped, ErrOwnerOnly},
		{"already there", notOwner, grouped2, grouped, nil},
		{"the same book", notOwner, grouped2, grouped2, nil},
		{"already alone", notOwner, theirs, 0, nil},
		{"no such book", owner, 999, grouped, ErrBookNotFound},
		{"no such target", owner, free, 999, ErrBookNotFound},
		{"no such target", notOwner, free, 999, ErrBookNotFound},
	} {
		before := count(t, db, `SELECT sum(id * work_id) FROM books`)
		if err := s.MoveEdition(ctx, uid, tt.isOwner, tt.book, tt.to); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
		if count(t, db, `SELECT sum(id * work_id) FROM books`) != before {
			t.Errorf("%s: something moved", tt.name)
		}
	}
	for _, book := range []int64{free, mine} {
		if err := s.MoveEdition(ctx, uid, notOwner, book, grouped); err != nil || work(t, db, book) != target {
			t.Errorf("moving %d: %v, work %d", book, err, work(t, db, book))
		}
	}
	if err := s.MoveEdition(ctx, uid, owner, theirs, grouped); err != nil || work(t, db, theirs) != target {
		t.Errorf("the owner moving a book others have: %v", err)
	}
	if n := count(t, db, `SELECT count(*) FROM works`); n != 2 {
		t.Errorf("%d works, want the target and the one addEdition leaves empty", n)
	}

	for _, pair := range [][2]int64{{grouped, 999}, {999, grouped}, {999, 999}} {
		if err := s.JoinWorks(ctx, pair[0], pair[1], nil); !errors.Is(err, ErrBookNotFound) {
			t.Errorf("join %v: %v", pair, err)
		}
	}
}

func TestShowEditionAndCopyEdition(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	hard := insertBook(t, db, "H")
	paper, other := addEdition(t, db, hard, "P"), insertBook(t, db, "Other")
	if _, err := s.ShowEdition(ctx, uid, paper); !errors.Is(err, ErrNotInLibrary) {
		t.Errorf("not in the library: %v", err)
	}
	if _, err := s.ShowEdition(ctx, uid, 999); !errors.Is(err, ErrNotInLibrary) {
		t.Errorf("no such book: %v", err)
	}
	record(t, s, uid, hard, "h", Patch{Rating: ptr(Rating(4))})
	if e, err := s.ShowEdition(ctx, uid, paper); err != nil || e.Book.ID != paper || e.Rating != 4 {
		t.Errorf("ShowEdition = %+v, %v", e, err)
	}
	d, err := s.Get(ctx, uid, hard)
	if err != nil || d.Book.ID != paper || len(d.Editions) != 2 || d.Editions[0].ID != hard {
		t.Fatalf("Get = %+v, %v", d, err)
	}

	id := d.Copies[0].ID
	if c, err := s.UpdateCopy(ctx, uid, id, CopyPatch{BookID: &paper}); err != nil || c.BookID != paper || c.Notes != "h" {
		t.Errorf("UpdateCopy = %+v, %v", c, err)
	}
	for _, bad := range []int64{other, 999, 0} {
		var ve *ValidationError
		if _, err := s.UpdateCopy(ctx, uid, id, CopyPatch{BookID: &bad}); !errors.As(err, &ve) || ve.Field != "book_id" {
			t.Errorf("copy to book %d: %v, want a validation error", bad, err)
		}
	}
	ex, err := s.Export(ctx, uid)
	if err != nil || len(ex.Entries) != 1 || len(ex.Entries[0].Editions) != 2 || ex.Entries[0].Copies[0].BookID != paper {
		t.Errorf("export = %+v, %v", ex.Entries, err)
	}
}

// FillOnly adds to an entry without changing what is there.
func TestImportFillOnly(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	hard := insertBook(t, db, "H")
	paper := addEdition(t, db, hard, "P")
	record(t, s, uid, hard, "h", Patch{Status: ptr(StatusWanted), Rating: ptr(Rating(4)), Notes: ptr("one")})
	second := ImportEntry{FillOnly: true, Copy: &CopyInput{}, Shelves: []string{"p"}, Patch: Patch{
		Status: ptr(StatusRead), Rating: ptr(Rating(4)), Notes: ptr("two")}, Reading: ReadingDates{FinishedOn: "2024-02-01"}}
	for range 2 {
		got, err := s.Import(ctx, uid, paper, second)
		if err != nil || got.Created || !slices.Equal(got.Kept, []string{"status “Read” (kept “Want to read”)"}) {
			t.Fatalf("Import = %+v, %v", got, err)
		}
		wantEntry(t, s, uid, paper, fmt.Sprintf("shows %d: wanted 4 %q; reading  to 2024-02-01, copy of %d, copy of %d, shelf all, shelf h, shelf p, tag h",
			hard, "one\n\ntwo", hard, paper))
	}
}

// Whatever is moved where, nobody loses a copy, a shelf, a tag, a note or a
// book they track.
func TestRegroupLosesNothing(t *testing.T) {
	s, db, _ := newRegroupService(t)
	ctx := t.Context()
	rnd := rand.New(rand.NewPCG(84, 1))
	var bookIDs, userIDs []int64
	for i := range 6 {
		bookIDs = append(bookIDs, insertBook(t, db, fmt.Sprintf("B%d", i)))
	}
	for range 4 {
		u, _ := authtest.Login(t, db)
		userIDs = append(userIDs, u.ID)
		for i, bookID := range bookIDs {
			if rnd.IntN(3) == 0 {
				continue
			}
			name := fmt.Sprintf("u%db%d", u.ID, i)
			record(t, s, u.ID, bookID, name, Patch{Status: ptr(progress[rnd.IntN(len(progress))]),
				Rating: ptr(Rating(rnd.IntN(6))), Notes: ptr("note " + name)})
			must[Reading](t)(s.AddReading(ctx, u.ID, bookID, ReadingDates{StartedOn: fmt.Sprintf("2024-%02d-%02d", len(userIDs), i+1)}))
		}
	}
	copies := func() string {
		var out string
		if err := db.QueryRowContext(ctx, `SELECT group_concat(id || ':' || user_id || ':' || book_id || ':' || notes)
			FROM (SELECT * FROM copies ORDER BY id)`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := copies()
	names := count(t, db, `SELECT count(*) FROM tags`) // one for each entry, as with the readings
	for step := range 150 {
		book, to := bookIDs[rnd.IntN(len(bookIDs))], int64(0)
		if rnd.IntN(3) > 0 {
			to = bookIDs[rnd.IntN(len(bookIDs))]
		}
		var err error
		if to != 0 && rnd.IntN(3) == 0 {
			err = s.JoinWorks(ctx, book, to, nil)
		} else {
			err = s.MoveEdition(ctx, userIDs[0], owner, book, to)
		}
		if err != nil {
			t.Fatalf("step %d: %v", step, err)
		}
		if got := copies(); got != before {
			t.Fatalf("step %d: copies changed:\n got %s\nwant %s", step, got, before)
		}
		for what, query := range map[string]string{
			"tags on a book":       `SELECT count(DISTINCT tag_id) FROM book_tags`,
			"shelves on a book":    `SELECT count(DISTINCT shelf_id) - 4 FROM shelf_books`, // each user also has "all"
			"readings":             `SELECT count(DISTINCT started_on) FROM readings`,
			"names found in notes": `SELECT count(*) FROM tags t WHERE EXISTS (SELECT 1 FROM user_books ub WHERE ub.user_id = t.user_id AND instr(ub.notes, 'note ' || t.name) > 0)`,
		} {
			if got := count(t, db, query); got != names {
				t.Fatalf("step %d: %d %s, want %d", step, got, what, names)
			}
		}
		if n := count(t, db, `SELECT count(*) FROM works w WHERE NOT EXISTS (SELECT 1 FROM books b WHERE b.work_id = w.id)`); n != 0 {
			t.Fatalf("step %d: %d works without editions", step, n)
		}
	}
}
