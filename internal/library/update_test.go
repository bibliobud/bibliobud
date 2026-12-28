package library

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests pin what a partial edit does: it changes the fields that are
// set and nothing else.

func TestUpdateChangesOnlySetFields(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	bid := insertBook(t, db, "Dune")
	if _, err := s.AddCopy(ctx, uid, bid, CopyInput{}); err != nil {
		t.Fatal(err)
	}
	full := Patch{
		Status: ptr(StatusRead), Rating: ptr(Rating(4)), StartedOn: ptr("2024-01-02"),
		FinishedOn: ptr("2024-02-29"), Notes: ptr("great"),
	}
	for _, tc := range []struct {
		name  string
		p     Patch
		apply func(*Entry)
	}{
		{"nothing", Patch{}, func(e *Entry) {}},
		{"status", Patch{Status: ptr(StatusDNF)}, func(e *Entry) { e.Status = StatusDNF }},
		{"rating", Patch{Rating: ptr(Rating(1))}, func(e *Entry) { e.Rating = 1 }},
		{"started_on", Patch{StartedOn: ptr("2023-12-31")}, func(e *Entry) { e.StartedOn = "2023-12-31" }},
		{"finished_on", Patch{FinishedOn: ptr("2025-01-01")}, func(e *Entry) { e.FinishedOn = "2025-01-01" }},
		{"notes", Patch{Notes: ptr("a\x00b\né")}, func(e *Entry) { e.Notes = "a\x00b\né" }},
		{"clear status", Patch{Status: ptr(StatusNone)}, func(e *Entry) { e.Status = StatusNone }},
		{"clear rating", Patch{Rating: ptr(Rating(0))}, func(e *Entry) { e.Rating = 0 }},
		{"clear started_on", Patch{StartedOn: ptr("")}, func(e *Entry) { e.StartedOn = "" }},
		{"clear finished_on", Patch{FinishedOn: ptr("")}, func(e *Entry) { e.FinishedOn = "" }},
		{"clear notes", Patch{Notes: ptr("")}, func(e *Entry) { e.Notes = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, _, err := s.Update(ctx, uid, bid, full)
			if err != nil {
				t.Fatal(err)
			}
			tc.apply(&want)
			got, created, err := s.Update(ctx, uid, bid, tc.p)
			if err != nil || created {
				t.Fatalf("Update = %v, created %v", err, created)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("returned %+v\nwant %+v", got, want)
			}
			stored, err := s.Get(ctx, uid, bid)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(stored.Entry, want) {
				t.Errorf("stored %+v\nwant %+v", stored.Entry, want)
			}
		})
	}

	// Cleared fields are stored as NULL, which the status filter relies on.
	if _, _, err := s.Update(ctx, uid, bid, Patch{
		Status: ptr(StatusNone), Rating: ptr(Rating(0)), StartedOn: ptr(""), FinishedOn: ptr(""),
	}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT count(*) FROM user_books JOIN readings USING (user_id, work_id)
		WHERE status IS NULL AND rating IS NULL AND started_on IS NULL AND finished_on IS NULL`); n != 1 {
		t.Error("cleared fields are not all NULL")
	}
}

func TestUpdateCopyChangesOnlySetFields(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	bid := insertBook(t, db, "Dune")
	c, err := s.AddCopy(ctx, uid, bid, CopyInput{})
	if err != nil {
		t.Fatal(err)
	}
	bystander, err := s.AddCopy(ctx, uid, bid, CopyInput{Format: "ebook"})
	if err != nil {
		t.Fatal(err)
	}
	full := CopyPatch{
		Format: ptr("hardcover"), Condition: ptr("good"), Signed: ptr(true),
		AcquiredOn: ptr("2020-05-01"), Notes: ptr("gift"),
	}
	for _, tc := range []struct {
		name  string
		p     CopyPatch
		apply func(*Copy)
	}{
		{"nothing", CopyPatch{}, func(c *Copy) {}},
		{"format", CopyPatch{Format: ptr("paperback")}, func(c *Copy) { c.Format = "paperback" }},
		{"condition", CopyPatch{Condition: ptr("poor")}, func(c *Copy) { c.Condition = "poor" }},
		{"acquired_on", CopyPatch{AcquiredOn: ptr("2021-06-02")}, func(c *Copy) { c.AcquiredOn = "2021-06-02" }},
		{"notes", CopyPatch{Notes: ptr("lent out")}, func(c *Copy) { c.Notes = "lent out" }},
		{"clear format", CopyPatch{Format: ptr("")}, func(c *Copy) { c.Format = "" }},
		{"clear condition", CopyPatch{Condition: ptr("")}, func(c *Copy) { c.Condition = "" }},
		{"clear signed", CopyPatch{Signed: ptr(false)}, func(c *Copy) { c.Signed = false }},
		{"clear acquired_on", CopyPatch{AcquiredOn: ptr("")}, func(c *Copy) { c.AcquiredOn = "" }},
		{"clear notes", CopyPatch{Notes: ptr("")}, func(c *Copy) { c.Notes = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, err := s.UpdateCopy(ctx, uid, c.ID, full)
			if err != nil {
				t.Fatal(err)
			}
			tc.apply(&want)
			got, err := s.UpdateCopy(ctx, uid, c.ID, tc.p)
			if err != nil || got != want {
				t.Errorf("returned %+v, %v\nwant %+v", got, err, want)
			}
			if stored, err := s.Copy(ctx, uid, c.ID); err != nil || stored != want {
				t.Errorf("stored %+v, %v\nwant %+v", stored, err, want)
			}
		})
	}
	if got, err := s.Copy(ctx, uid, bystander.ID); err != nil || got != bystander {
		t.Errorf("the other copy = %+v, %v; want it unchanged", got, err)
	}
}

func TestUpdateCopyErrors(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	c, err := s.AddCopy(ctx, uid, insertBook(t, db, "Dune"), CopyInput{Format: "ebook", Notes: "gift"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []CopyPatch{{}, {Notes: ptr("x")}} {
		if _, err := s.UpdateCopy(ctx, uid, 9999, p); !errors.Is(err, ErrCopyNotFound) {
			t.Errorf("unknown copy, patch %+v = %v, want ErrCopyNotFound", p, err)
		}
	}
	for field, p := range map[string]CopyPatch{
		"format":      {Format: ptr("scroll")},
		"condition":   {Condition: ptr("mint")},
		"acquired_on": {AcquiredOn: ptr("2024-02-30")},
		"notes":       {Format: ptr("other"), Notes: ptr(strings.Repeat("x", MaxNotes+1))},
	} {
		// The value is checked before the copy is looked up.
		for _, id := range []int64{c.ID, 9999} {
			if _, err := s.UpdateCopy(ctx, uid, id, p); !isField(err, field) {
				t.Errorf("bad %s on copy %d = %v, want a ValidationError", field, id, err)
			}
		}
	}
	if got, err := s.Copy(ctx, uid, c.ID); err != nil || got != c {
		t.Errorf("after rejected edits = %+v, %v; want %+v", got, err, c)
	}
}

func TestUpdateShelf(t *testing.T) {
	s, _, uid := newService(t)
	ctx := t.Context()
	taken := must[Collection](t)(s.CreateCollection(ctx, uid, Shelf, "Taken", 1))
	sh := must[Collection](t)(s.CreateCollection(ctx, uid, Shelf, "SF", 2))

	for _, tc := range []struct {
		p        CollectionPatch
		name     string
		position int
	}{
		{CollectionPatch{}, "SF", 2},
		{CollectionPatch{Name: ptr(" Sci-Fi ")}, "Sci-Fi", 2},
		{CollectionPatch{Position: ptr(7)}, "Sci-Fi", 7},
		{CollectionPatch{Name: ptr("sci-fi"), Position: ptr(0)}, "sci-fi", 0},
	} {
		want := Collection{Kind: Shelf, ID: sh.ID, Name: tc.name, Position: tc.position}
		if got, err := s.UpdateCollection(ctx, uid, CollectionID{Shelf, sh.ID}, tc.p); err != nil || got != want {
			t.Errorf("UpdateShelf(%+v) = %+v, %v; want %+v", tc.p, got, err, want)
		}
	}

	// A rejected edit changes nothing, not even its valid half.
	if _, err := s.UpdateCollection(ctx, uid, CollectionID{Shelf, sh.ID}, CollectionPatch{Name: ptr("TAKEN"), Position: ptr(9)}); !errors.Is(err, ErrShelfExists) {
		t.Errorf("taken name = %v, want ErrShelfExists", err)
	}
	if _, err := s.UpdateCollection(ctx, uid, CollectionID{Shelf, sh.ID}, CollectionPatch{Name: ptr("New"), Position: ptr(-1)}); !isField(err, "position") {
		t.Errorf("bad position = %v, want a position error", err)
	}
	// Values are checked name first, and before the shelf is looked up.
	if _, err := s.UpdateCollection(ctx, uid, CollectionID{Shelf, 9999}, CollectionPatch{Name: ptr(" "), Position: ptr(-1)}); !isField(err, "name") {
		t.Errorf("bad name and position = %v, want a name error", err)
	}
	if _, err := s.UpdateCollection(ctx, uid, CollectionID{Shelf, 9999}, CollectionPatch{Name: ptr("Taken")}); !errors.Is(err, ErrShelfNotFound) {
		t.Errorf("taken name on an unknown shelf = %v, want ErrShelfNotFound", err)
	}
	if _, err := s.UpdateCollection(ctx, uid, CollectionID{Shelf, 9999}, CollectionPatch{}); !errors.Is(err, ErrShelfNotFound) {
		t.Errorf("empty edit of an unknown shelf = %v, want ErrShelfNotFound", err)
	}
	want := []Collection{{Kind: Shelf, ID: sh.ID, Name: "sci-fi"}, taken}
	if got := must[[]Collection](t)(s.Collections(ctx, uid, Shelf)); !reflect.DeepEqual(got, want) {
		t.Errorf("shelves = %+v, want %+v", got, want)
	}
}

func TestRenameTag(t *testing.T) {
	s, _, uid := newService(t)
	ctx := t.Context()
	taken := must[Collection](t)(s.CreateCollection(ctx, uid, Tag, "aaa", 0))
	tag := must[Collection](t)(s.CreateCollection(ctx, uid, Tag, "classic", 0))

	if got, err := s.UpdateCollection(ctx, uid, CollectionID{Tag, tag.ID}, CollectionPatch{Name: ptr(" Classic ")}); err != nil || got != (Collection{Kind: Tag, ID: tag.ID, Name: "Classic"}) {
		t.Errorf("case-only rename = %+v, %v", got, err)
	}
	if _, err := s.UpdateCollection(ctx, uid, CollectionID{Tag, tag.ID}, CollectionPatch{Name: ptr("AAA")}); !errors.Is(err, ErrTagExists) {
		t.Errorf("taken name = %v, want ErrTagExists", err)
	}
	if _, err := s.UpdateCollection(ctx, uid, CollectionID{Tag, tag.ID}, CollectionPatch{Name: ptr("")}); !isField(err, "name") {
		t.Errorf("blank name = %v, want a name error", err)
	}
	if _, err := s.UpdateCollection(ctx, uid, CollectionID{Tag, 9999}, CollectionPatch{Name: ptr("x")}); !errors.Is(err, ErrTagNotFound) {
		t.Errorf("unknown tag = %v, want ErrTagNotFound", err)
	}
	want := []Collection{taken, {Kind: Tag, ID: tag.ID, Name: "Classic"}}
	if got := must[[]Collection](t)(s.Collections(ctx, uid, Tag)); !reflect.DeepEqual(got, want) {
		t.Errorf("tags = %+v, want %+v", got, want)
	}
}

// An import that sets some fields of an entry already in the library keeps
// the rest, and links its shelves and tags.
func TestImportOntoExistingEntry(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	bid := insertBook(t, db, "Dune")
	added := time.Date(2020, 5, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return added }
	want, _, err := s.Update(ctx, uid, bid, Patch{
		Status: ptr(StatusReading), Rating: ptr(Rating(3)), StartedOn: ptr("2024-01-02"), Notes: ptr("mine"),
	})
	if err != nil {
		t.Fatal(err)
	}
	linked := added.Add(time.Hour)
	s.now = func() time.Time { return linked }
	created, err := s.Import(ctx, uid, bid, ImportEntry{
		Patch:   Patch{Status: ptr(StatusRead)},
		Reading: ReadingDates{"2024-01-02", "2024-02-03"},
		AddedAt: added.AddDate(-1, 0, 0),
		Shelves: []string{"a", "b"}, Tags: []string{"x", "y"},
	})
	if err != nil || created.Created {
		t.Fatalf("Import = %v, created %v", err, created)
	}
	want.Status, want.FinishedOn = StatusRead, "2024-02-03"
	d, err := s.Get(ctx, uid, bid)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.Entry, want) {
		t.Errorf("entry = %+v\nwant %+v", d.Entry, want)
	}
	if len(d.Shelves) != 2 || len(d.Tags) != 2 {
		t.Errorf("shelves = %+v, tags = %+v; want two of each", d.Shelves, d.Tags)
	}
	if n := count(t, db, `SELECT count(*) FROM shelf_books WHERE added_at = $1`, linked); n != 2 {
		t.Errorf("%d shelf links dated when they were imported, want 2", n)
	}
}

// Requests that change different fields of the same row at the same time
// must not undo each other.
func TestSimultaneousEdits(t *testing.T) {
	s, db, uid := newService(t)
	ctx := t.Context()
	bid := insertBook(t, db, "Dune")
	c, err := s.AddCopy(ctx, uid, bid, CopyInput{})
	if err != nil {
		t.Fatal(err)
	}
	sh := must[Collection](t)(s.CreateCollection(ctx, uid, Shelf, "start", 0))

	entry := func(p Patch) func() error {
		return func() error { _, _, err := s.Update(ctx, uid, bid, p); return err }
	}
	cp := func(p CopyPatch) func() error {
		return func() error { _, err := s.UpdateCopy(ctx, uid, c.ID, p); return err }
	}
	shelf := func(p CollectionPatch) func() error {
		return func() error { _, err := s.UpdateCollection(ctx, uid, CollectionID{Shelf, sh.ID}, p); return err }
	}
	for round := range 20 {
		// Alternate between two sets of values, so every round changes
		// every field.
		status, rating, date, notes, format, signed, name, position := StatusRead, Rating(4.5), "2024-01-02", "odd", "ebook", true, "odd", 1
		if round%2 == 0 {
			status, rating, date, notes, format, signed, name, position = StatusNone, 0, "", "", "", false, "even", 0
		}
		edits := []func() error{
			entry(Patch{Status: &status}), entry(Patch{Rating: &rating}), entry(Patch{StartedOn: &date}),
			entry(Patch{FinishedOn: &date}), entry(Patch{Notes: &notes}),
			cp(CopyPatch{Format: &format}), cp(CopyPatch{Signed: &signed}),
			cp(CopyPatch{AcquiredOn: &date}), cp(CopyPatch{Notes: &notes}),
			shelf(CollectionPatch{Name: &name}), shelf(CollectionPatch{Position: &position}),
		}
		var wg sync.WaitGroup
		for _, edit := range edits {
			wg.Go(func() {
				if err := edit(); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()

		d, err := s.Get(ctx, uid, bid)
		if err != nil {
			t.Fatal(err)
		}
		if d.Status != status || d.Rating != rating || d.StartedOn != date || d.FinishedOn != date || d.Notes != notes {
			t.Fatalf("round %d: an entry edit was lost: %+v", round, d.Entry)
		}
		if want := (Copy{ID: c.ID, WorkID: c.WorkID, BookID: bid, Format: format, Signed: signed, AcquiredOn: date, Notes: notes}); d.Copies[0] != want {
			t.Fatalf("round %d: a copy edit was lost: %+v, want %+v", round, d.Copies[0], want)
		}
		if got := must[[]Collection](t)(s.Collections(ctx, uid, Shelf))[0]; got.Name != name || got.Position != position {
			t.Fatalf("round %d: a shelf edit was lost: %+v", round, got)
		}
	}
}
