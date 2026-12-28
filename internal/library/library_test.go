package library

import (
	"database/sql"
	"encoding/base64"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
)

// insertBook adds a shared book with plain SQL and returns its id.
func insertBook(t *testing.T, db *sql.DB, title string) int64 {
	t.Helper()
	var id int64
	err := db.QueryRowContext(t.Context(),
		`INSERT INTO books (work_id, title, authors, source, created_at) VALUES ($1, $2, $3, 'manual', $4) RETURNING id`,
		dbtest.NewWork(t, db), title, `["Ann Author","Bo Writer"]`, time.Now().UTC()).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func newService(t *testing.T) (*Service, *sql.DB, int64) {
	t.Helper()
	db := dbtest.Open(t)
	u, _ := authtest.Login(t, db)
	return New(db), db, u.ID
}

func ptr[T any](v T) *T { return &v }

func count(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAddAndGet(t *testing.T) {
	s, db, uid := newService(t)
	bid := insertBook(t, db, "Dune")

	e, created, err := s.Add(t.Context(), uid, bid)
	if err != nil || !created {
		t.Fatalf("Add = %v, created %v", err, created)
	}
	if e.Book.Title != "Dune" || len(e.Book.Authors) != 2 || e.Status != StatusNone || e.Owned() {
		t.Fatalf("entry = %+v", e)
	}
	if _, created, err := s.Add(t.Context(), uid, bid); err != nil || created {
		t.Fatalf("second Add = %v, created %v; want no error, not created", err, created)
	}

	d, err := s.Get(t.Context(), uid, bid)
	if err != nil {
		t.Fatal(err)
	}
	if d.Copies == nil || d.Shelves == nil || d.Tags == nil {
		t.Fatalf("detail slices must not be nil: %+v", d)
	}

	if _, _, err := s.Add(t.Context(), uid, 9999); !errors.Is(err, ErrBookNotFound) {
		t.Fatalf("Add unknown book = %v, want ErrBookNotFound", err)
	}
	if _, err := s.Get(t.Context(), uid, 9999); !errors.Is(err, ErrNotInLibrary) {
		t.Fatalf("Get unknown book = %v, want ErrNotInLibrary", err)
	}
}

func TestUpdate(t *testing.T) {
	s, db, uid := newService(t)
	bid := insertBook(t, db, "Dune")

	// Update anchors the entry.
	e, created, err := s.Update(t.Context(), uid, bid, Patch{
		Status: ptr(StatusRead), Rating: ptr(Rating(4)), StartedOn: ptr("2024-01-02"),
		FinishedOn: ptr("2024-02-29"), Notes: ptr("great"),
	})
	if err != nil || !created {
		t.Fatalf("Update = %v, created %v", err, created)
	}
	if e.Status != StatusRead || e.Rating != 4 || e.StartedOn != "2024-01-02" || e.FinishedOn != "2024-02-29" || e.Notes != "great" {
		t.Fatalf("entry = %+v", e)
	}

	// A partial patch leaves the other fields alone.
	e, _, err = s.Update(t.Context(), uid, bid, Patch{Rating: ptr(Rating(5))})
	if err != nil || e.Rating != 5 || e.Status != StatusRead || e.Notes != "great" {
		t.Fatalf("partial update = %+v, %v", e, err)
	}

	// Zero values clear.
	e, created, err = s.Update(t.Context(), uid, bid, Patch{
		Status: ptr(StatusNone), Rating: ptr(Rating(0)), StartedOn: ptr(""), FinishedOn: ptr(""), Notes: ptr(""),
	})
	if err != nil || created {
		t.Fatalf("clear = %v, created %v", err, created)
	}
	if e.Status != StatusNone || e.Rating != 0 || e.StartedOn != "" || e.FinishedOn != "" || e.Notes != "" {
		t.Fatalf("cleared entry = %+v", e)
	}
}

// TestRatingsAreExact checks that a rating comes back as it was given.
func TestRatingsAreExact(t *testing.T) {
	s, db, uid := newService(t)
	bid := insertBook(t, db, "Dune")
	for _, r := range []Rating{0.5, 1, 1.5, 2, 2.5, 3, 3.5, 4, 4.5, 5, 3.7, 0.01} {
		if _, _, err := s.Update(t.Context(), uid, bid, Patch{Rating: &r}); err != nil {
			t.Fatalf("rating %v: %v", r, err)
		}
		if e, err := s.Get(t.Context(), uid, bid); err != nil || e.Rating != r {
			t.Errorf("rating %v came back as %v, %v", r, e.Rating, err)
		}
	}
}

func TestValidation(t *testing.T) {
	s, db, uid := newService(t)
	bid := insertBook(t, db, "Dune")
	bad := []struct {
		field string
		p     Patch
	}{
		{"status", Patch{Status: ptr(Status("owned"))}},
		{"rating", Patch{Rating: ptr(Rating(5.01))}},
		{"rating", Patch{Rating: ptr(Rating(math.NaN()))}},
		{"rating", Patch{Rating: ptr(Rating(-1))}},
		{"started_on", Patch{StartedOn: ptr("2024-02-30")}},
		{"finished_on", Patch{FinishedOn: ptr("2024-1-2")}},
		{"notes", Patch{Notes: ptr(strings.Repeat("x", MaxNotes+1))}},
	}
	for _, tc := range bad {
		_, _, err := s.Update(t.Context(), uid, bid, tc.p)
		var verr *ValidationError
		if !errors.As(err, &verr) || verr.Field != tc.field {
			t.Errorf("%+v: err = %v, want ValidationError for %s", tc.p, err, tc.field)
		}
	}
	// A rejected update must not have anchored the entry.
	if _, err := s.Get(t.Context(), uid, bid); !errors.Is(err, ErrNotInLibrary) {
		t.Fatalf("Get after rejected updates = %v, want ErrNotInLibrary", err)
	}

	badCopies := []struct {
		field string
		in    CopyInput
	}{
		{"format", CopyInput{Format: "scroll"}},
		{"condition", CopyInput{Condition: "mint"}},
		{"acquired_on", CopyInput{AcquiredOn: "yesterday"}},
	}
	for _, tc := range badCopies {
		_, err := s.AddCopy(t.Context(), uid, bid, tc.in)
		var verr *ValidationError
		if !errors.As(err, &verr) || verr.Field != tc.field {
			t.Errorf("%+v: err = %v, want ValidationError for %s", tc.in, err, tc.field)
		}
	}
}

func TestCopies(t *testing.T) {
	s, db, uid := newService(t)
	bid := insertBook(t, db, "Dune")

	// Adding a copy anchors the entry, and makes the book owned.
	c, err := s.AddCopy(t.Context(), uid, bid, CopyInput{Format: "hardcover", Condition: "good", Signed: true, AcquiredOn: "2020-05-01", Notes: "gift"})
	if err != nil {
		t.Fatal(err)
	}
	if c.BookID != bid || c.Format != "hardcover" || !c.Signed || c.AcquiredOn != "2020-05-01" || c.Notes != "gift" {
		t.Fatalf("copy = %+v", c)
	}
	d, err := s.Get(t.Context(), uid, bid)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Owned() || d.CopyCount != 1 || len(d.Copies) != 1 || d.Copies[0] != c {
		t.Fatalf("detail = %+v", d)
	}

	c, err = s.UpdateCopy(t.Context(), uid, c.ID, CopyPatch{Signed: ptr(false), AcquiredOn: ptr("")})
	if err != nil || c.Signed || c.AcquiredOn != "" || c.Format != "hardcover" {
		t.Fatalf("UpdateCopy = %+v, %v", c, err)
	}

	// Another user can't see, change or delete it.
	other, _ := authtest.Login(t, db)
	if _, err := s.Copy(t.Context(), other.ID, c.ID); !errors.Is(err, ErrCopyNotFound) {
		t.Fatalf("other user's Copy = %v", err)
	}
	if _, err := s.UpdateCopy(t.Context(), other.ID, c.ID, CopyPatch{Notes: ptr("mine")}); !errors.Is(err, ErrCopyNotFound) {
		t.Fatalf("other user's UpdateCopy = %v", err)
	}
	if err := s.DeleteCopy(t.Context(), other.ID, c.ID); !errors.Is(err, ErrCopyNotFound) {
		t.Fatalf("other user's DeleteCopy = %v", err)
	}

	// Deleting the last copy keeps the entry, no longer owned.
	if err := s.DeleteCopy(t.Context(), uid, c.ID); err != nil {
		t.Fatal(err)
	}
	d, err = s.Get(t.Context(), uid, bid)
	if err != nil || d.Owned() {
		t.Fatalf("after deleting the copy: %+v, %v", d, err)
	}
	if err := s.DeleteCopy(t.Context(), uid, c.ID); !errors.Is(err, ErrCopyNotFound) {
		t.Fatalf("second DeleteCopy = %v", err)
	}
	if _, err := s.AddCopy(t.Context(), uid, 9999, CopyInput{}); !errors.Is(err, ErrBookNotFound) {
		t.Fatalf("AddCopy unknown book = %v", err)
	}
}

func TestRemoveCascades(t *testing.T) {
	s, db, uid := newService(t)
	bid := insertBook(t, db, "Dune")
	if _, err := s.AddCopy(t.Context(), uid, bid, CopyInput{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	var shelfID, tagID int64
	if err := db.QueryRowContext(t.Context(), `INSERT INTO shelves (user_id, name) VALUES ($1, 'Favs') RETURNING id`, uid).Scan(&shelfID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(t.Context(), `INSERT INTO tags (user_id, name) VALUES ($1, 'scifi') RETURNING id`, uid).Scan(&tagID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO shelf_books (shelf_id, user_id, work_id, added_at) VALUES ($1, $2, (SELECT work_id FROM books WHERE id = $3), $4)`, shelfID, uid, bid, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO book_tags (user_id, work_id, tag_id) VALUES ($1, (SELECT work_id FROM books WHERE id = $2), $3)`, uid, bid, tagID); err != nil {
		t.Fatal(err)
	}

	d, err := s.Get(t.Context(), uid, bid)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Shelves) != 1 || d.Shelves[0] != (Ref{shelfID, "Favs"}) || len(d.Tags) != 1 || d.Tags[0] != (Ref{tagID, "scifi"}) {
		t.Fatalf("shelves %v, tags %v", d.Shelves, d.Tags)
	}

	if err := s.Remove(t.Context(), uid, bid); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"user_books", "copies", "shelf_books", "book_tags"} {
		if n := count(t, db, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("%s has %d rows after Remove, want 0", table, n)
		}
	}
	// The shelf, the tag and the shared book stay.
	if n := count(t, db, `SELECT count(*) FROM shelves`) + count(t, db, `SELECT count(*) FROM tags`) + count(t, db, `SELECT count(*) FROM books`); n != 3 {
		t.Errorf("shelves+tags+books = %d, want 3", n)
	}
	if err := s.Remove(t.Context(), uid, bid); !errors.Is(err, ErrNotInLibrary) {
		t.Fatalf("second Remove = %v", err)
	}
}

func TestList(t *testing.T) {
	s, db, uid := newService(t)
	other, _ := authtest.Login(t, db)

	// Seven books; the first three share an added_at, so book_id breaks
	// the tie.
	base := time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC)
	var ids []int64
	for i := range 7 {
		bid := insertBook(t, db, "Book "+string(rune('A'+i)))
		ids = append(ids, bid)
		at := base
		if i >= 3 {
			at = base.Add(time.Duration(i) * time.Minute)
		}
		s.now = func() time.Time { return at }
		status := Status("")
		if i%2 == 0 {
			status = StatusReading
		}
		if _, _, err := s.Update(t.Context(), uid, bid, Patch{Status: &status}); err != nil {
			t.Fatal(err)
		}
	}
	// Another user's entry never shows up.
	if _, _, err := s.Add(t.Context(), other.ID, ids[0]); err != nil {
		t.Fatal(err)
	}

	// Newest first: 6, 5, 4, 3, then the tie 2, 1, 0 by book id descending.
	want := []int64{ids[6], ids[5], ids[4], ids[3], ids[2], ids[1], ids[0]}
	var got []int64
	cursor := ""
	pages := 0
	for {
		items, next, err := s.List(t.Context(), uid, ListOptions{Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, e := range items {
			got = append(got, e.Book.ID)
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if pages != 4 || !slices.Equal(got, want) {
		t.Fatalf("paged ids = %v in %d pages, want %v in 4", got, pages, want)
	}

	items, next, err := s.List(t.Context(), uid, ListOptions{Status: "reading"})
	if err != nil || next != "" {
		t.Fatal(err, next)
	}
	if got := bookIDs(items); !slices.Equal(got, []int64{ids[6], ids[4], ids[2], ids[0]}) {
		t.Fatalf("reading = %v", got)
	}
	items, _, err = s.List(t.Context(), uid, ListOptions{Status: StatusFilterNone})
	if err != nil {
		t.Fatal(err)
	}
	if got := bookIDs(items); !slices.Equal(got, []int64{ids[5], ids[3], ids[1]}) {
		t.Fatalf("none = %v", got)
	}
	items, _, err = s.List(t.Context(), uid, ListOptions{Status: "read"})
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("read = %v, %v; want an empty, non-nil list", items, err)
	}

	for _, opts := range []ListOptions{{Status: "owned"}, {Limit: -1}, {Limit: MaxLimit + 1}} {
		var verr *ValidationError
		if _, _, err := s.List(t.Context(), uid, opts); !errors.As(err, &verr) {
			t.Errorf("List(%+v) = %v, want a ValidationError", opts, err)
		}
	}
	for _, c := range []string{"!!", "bm90LWEtY3Vyc29y", base64.RawURLEncoding.EncodeToString([]byte("2025-01-01T00:00:00Z|0"))} {
		if _, _, err := s.List(t.Context(), uid, ListOptions{Cursor: c}); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("cursor %q: err = %v, want ErrInvalidCursor", c, err)
		}
	}
}

func bookIDs(es []Entry) []int64 {
	var out []int64
	for _, e := range es {
		out = append(out, e.Book.ID)
	}
	return out
}
