package books_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/books/bookstest"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
)

// keptEnv is a service on a fake Open Library that knows one work, OL1W.
type keptEnv struct {
	*testing.T
	db  *sql.DB
	svc *books.Service
	ol  *bookstest.OpenLibrary
}

const (
	isbnA = "9780306406157"
	isbnB = "9781861972712"
	isbnC = "9780140328721"
)

func newKeptEnv(t *testing.T, editions ...bookstest.WorkEdition) keptEnv {
	e := keptEnv{T: t, db: dbtest.Open(t)}
	e.svc, e.ol = bookstest.NewService(t, e.db)
	e.ol.SetSearch(bookstest.SearchDoc{Title: "Weyward", Authors: []string{"Emilia Hart", "A. Writer"}, ISBNs: []string{isbnA},
		Work: "OL1W", Editions: len(editions)})
	e.ol.SetWorkEditions("OL1W", editions...)
	return e
}

// restart builds a new service on the same database.
func (e *keptEnv) restart() {
	svc, err := books.New(e.db, books.Options{OpenLibraryURL: e.ol.URL, HTTPClient: e.ol.Client(), RequestInterval: time.Nanosecond})
	if err != nil {
		e.Fatal(err)
	}
	e.svc = svc
}

func (e *keptEnv) search(q string) []books.Result {
	e.Helper()
	got, err := e.svc.SearchOpenLibrary(e.Context(), q, 0)
	if err != nil {
		e.Fatal(err)
	}
	return got
}

func (e *keptEnv) list(offset int) (editions []books.Result, more bool) {
	e.Helper()
	editions, more, err := e.svc.OpenLibraryEditions(e.Context(), "OL1W", offset)
	if err != nil {
		e.Fatal(err)
	}
	return editions, more
}

// wantRequests fails unless do makes the server ask Open Library n times.
func (e *keptEnv) wantRequests(n int64, what string, do func()) {
	e.Helper()
	before := e.ol.Requests.Load()
	do()
	if got := e.ol.Requests.Load() - before; got != n {
		e.Errorf("%s: %d requests, want %d", what, got, n)
	}
}

func TestRepeatedSearch(t *testing.T) {
	e := newKeptEnv(t)
	var first []books.Result
	e.wantRequests(1, "a new search", func() { first = e.search("Weyward  Hart") })
	e.wantRequests(0, "the same search", func() {
		if again := e.search("weyward hart"); resultsJSON(t, again) != resultsJSON(t, first) || len(again) != 1 {
			t.Errorf("again = %+v, want %+v", again, first)
		}
	})
	e.ol.SetSearch()
	e.wantRequests(1, "nothing found is remembered", func() { e.search("zzz"); e.search("zzz") })

	e.ol.FailWith(http.StatusServiceUnavailable)
	if _, err := e.svc.SearchOpenLibrary(t.Context(), "emma", 0); !errors.Is(err, books.ErrBusy) {
		t.Errorf("err = %v", err)
	}
	e.ol.FailWith(0)
	e.wantRequests(1, "after a failure", func() { e.search("emma") })
}

func TestKeptList(t *testing.T) {
	var editions []bookstest.WorkEdition
	for range books.EditionsPageSize + 2 {
		editions = append(editions, bookstest.WorkEdition{Title: "Weyward"})
	}
	editions[0] = bookstest.WorkEdition{Title: "Weyward", ISBN: isbnA, Publisher: "Borough", PublishDate: "2023", Pages: 336, Format: "Paperback", CoverID: 7}
	e := newKeptEnv(t, editions...)
	e.search("weyward")

	first, more := e.list(0)
	last, moreLast := e.list(books.EditionsPageSize)
	if len(first) != books.EditionsPageSize || !more || len(last) != 2 || moreLast {
		t.Fatalf("pages of %d (more %v) and %d (more %v)", len(first), more, len(last), moreLast)
	}
	e.restart()
	e.wantRequests(0, "a kept list", func() {
		if again, more := e.list(0); resultsJSON(t, again) != resultsJSON(t, first) || !more {
			t.Errorf("first page again = %+v, more %v", again, more)
		}
		if again, more := e.list(books.EditionsPageSize); resultsJSON(t, again) != resultsJSON(t, last) || more {
			t.Errorf("last page again = %+v, more %v", again, more)
		}
	})
	e.search("weyward again") // must not replace what the list said
	e.wantRequests(0, "a list after a search", func() {
		if again, _ := e.list(0); resultsJSON(t, again) != resultsJSON(t, first) {
			t.Errorf("after a search = %+v", again[0])
		}
	})

	if _, err := e.db.ExecContext(t.Context(), `UPDATE openlibrary_editions SET fetched_at = $1`, time.Now().AddDate(-2, 0, 0)); err != nil {
		t.Fatal(err)
	}
	e.ol.FailWith(http.StatusServiceUnavailable)
	e.wantRequests(1, "an old list, Open Library down", func() {
		if old, _ := e.list(0); len(old) != books.EditionsPageSize {
			t.Errorf("%d editions, want the old list", len(old))
		}
	})
	e.ol.FailWith(0)
	// The list is shorter, and the first edition is now second.
	editions = append([]bookstest.WorkEdition{{Title: "New", ISBN: isbnB}}, editions[:books.EditionsPageSize-1]...)
	e.ol.SetWorkEditions("OL1W", editions...)
	e.wantRequests(1, "an old list", func() { e.list(0) })
	e.wantRequests(0, "a refreshed list", func() {
		got, more := e.list(0)
		if len(got) != books.EditionsPageSize || more || got[0].Title != "New" || got[1].ISBN13 != isbnA {
			t.Errorf("refreshed: %d editions, more %v, starting %+v", len(got), more, got[:2])
		}
	})
}

// A list alone doesn't name the authors, so it isn't kept.
func TestListWithoutSearch(t *testing.T) {
	e := newKeptEnv(t, bookstest.WorkEdition{Title: "Weyward", ISBN: isbnA})
	e.wantRequests(2, "a list without a search", func() { e.list(0); e.list(0) })
}

// A complete kept edition is stored as a lookup would store it, without
// asking. Anything less is looked up.
func TestLookupKeptEdition(t *testing.T) {
	complete := bookstest.WorkEdition{Title: "Weyward", Authors: []string{"A. Writer"}, ISBN: isbnA, Publisher: "Borough", PublishDate: "May 2023", Pages: 336, CoverID: 7}
	strange, nameless := complete, complete
	strange.Authors = []string{"A. Writer", "Somebody Else"}
	nameless.Title = ""
	other := bookstest.WorkEdition{Title: "Weyward", ISBN: isbnB}
	omnibus := complete
	omnibus.OtherWorks = []string{"OL2W"}
	typo := complete
	typo.Title, typo.Pages = "Weyword (typo)", 1
	for _, tt := range []struct {
		name     string
		editions []bookstest.WorkEdition
		prepare  func(e *keptEnv)
		requests int64
	}{
		{"complete", []bookstest.WorkEdition{complete, other}, nil, 0},
		{"no list", nil, func(e *keptEnv) { e.search("weyward") }, 1},
		{"an author without a name", []bookstest.WorkEdition{strange}, nil, 1},
		{"another work too, whose list isn't kept", []bookstest.WorkEdition{omnibus}, nil, 1},
		{"kept over a year ago", []bookstest.WorkEdition{typo}, func(e *keptEnv) {
			e.search("weyward")
			e.list(0)
			if _, err := e.db.ExecContext(e.Context(), `UPDATE openlibrary_editions SET fetched_at = $1`, time.Now().AddDate(-1, 0, -1)); err != nil {
				e.Fatal(err)
			}
		}, 1},
		{"no title", []bookstest.WorkEdition{nameless}, nil, 1},
		{"no authors at all", []bookstest.WorkEdition{complete}, func(e *keptEnv) {
			e.ol.SetSearch(bookstest.SearchDoc{Title: "Weyward", ISBNs: []string{isbnA}, Work: "OL1W", Editions: 1})
			e.search("weyward")
			e.list(0)
		}, 1},
		{"the ISBN is on two editions", []bookstest.WorkEdition{complete, other}, func(e *keptEnv) {
			e.search("weyward")
			e.list(0)
			if _, err := e.db.ExecContext(e.Context(), `UPDATE openlibrary_editions SET isbn13 = $1`, isbnA); err != nil {
				e.Fatal(err)
			}
		}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newKeptEnv(t, tt.editions...)
			e.ol.AddEdition(isbnA, bookstest.Edition{Title: "Weyward", Authors: []string{"A. Writer"}, Publisher: "Borough", PublishDate: "May 2023",
				Pages: 336, CoverID: 7, Work: "OL1W", WorkAuthors: []string{"Emilia Hart", "A. Writer"}})
			if tt.prepare != nil {
				tt.prepare(&e)
			} else {
				e.search("weyward")
				e.list(0)
			}
			e.wantRequests(tt.requests, "the lookup", func() {
				b, err := e.svc.LookupWithAuthor(t.Context(), isbnA)
				if err != nil {
					t.Fatal(err)
				}
				if b.Title != "Weyward" || !slices.Equal(b.Authors, []string{"A. Writer", "Emilia Hart"}) || b.Publisher != "Borough" ||
					b.PublishedYear != 2023 || b.PageCount != 336 || !strings.HasSuffix(b.CoverURL, "/7-M.jpg") ||
					b.OpenLibraryWork != "OL1W" || b.Source != books.SourceOpenLibrary {
					t.Errorf("stored %+v", b)
				}
			})
		})
	}
}

// What is kept never changes a stored book, or stores one by itself.
func TestKeptIsNotStored(t *testing.T) {
	e := newKeptEnv(t, bookstest.WorkEdition{Title: "Other", ISBN: isbnA}, bookstest.WorkEdition{Title: "Weyward", ISBN: isbnC})
	mine, err := e.svc.Add(t.Context(), books.NewBook{Title: "Mine", ISBN: isbnA, Source: books.SourceManual})
	if err != nil {
		t.Fatal(err)
	}
	e.search("weyward")
	e.list(0)
	if b, _, err := e.svc.Lookup(t.Context(), isbnA); err != nil || b.ID != mine.ID || b.Title != "Mine" {
		t.Errorf("stored book = %+v, %v", b, err)
	}
	if _, err := e.svc.ByISBN(t.Context(), isbnC); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("a kept edition was stored: %v", err)
	}
	if got := statsLine(e.svc); !strings.Contains(got, "editions.ok=1") {
		t.Errorf("stats = %q", got)
	}
}

// leaving is a transport for someone who leaves while Open Library answers.
type leaving struct {
	http.RoundTripper
	leave func()
}

func (l *leaving) RoundTrip(r *http.Request) (*http.Response, error) {
	l.leave()
	return l.RoundTripper.RoundTrip(r)
}

// An answer is kept even if whoever asked has left.
func TestAnswerKeptAfterLeaving(t *testing.T) {
	e := newKeptEnv(t, bookstest.WorkEdition{Title: "Weyward", ISBN: isbnA})
	e.ol.AddEdition(isbnB, bookstest.Edition{Title: "Dune"})
	transport := &leaving{RoundTripper: e.ol.Client().Transport}
	svc, err := books.New(e.db, books.Options{OpenLibraryURL: e.ol.URL, HTTPClient: &http.Client{Transport: transport}, RequestInterval: time.Nanosecond})
	if err != nil {
		t.Fatal(err)
	}
	for name, ask := range map[string]func(context.Context) error{
		"search": func(ctx context.Context) error { _, err := svc.SearchOpenLibrary(ctx, "weyward", 0); return err },
		"lookup": func(ctx context.Context) error { _, _, err := svc.Lookup(ctx, isbnB); return err },
	} {
		ctx, cancel := context.WithCancel(t.Context())
		transport.leave = cancel
		if err := ask(ctx); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := svc.ByISBN(t.Context(), isbnB); err != nil {
		t.Errorf("the lookup wasn't stored: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	transport.leave = cancel
	// The work is only known, and its list only kept, because the search was.
	_, _, _ = svc.OpenLibraryEditions(ctx, "OL1W", 0)
	e.wantRequests(0, "the list again", func() { e.list(0) })
}

// A search can say that a work has more editions than its kept list. The list
// is asked for again, but still used if that fails.
func TestKeptListCountChanges(t *testing.T) {
	e := newKeptEnv(t, bookstest.WorkEdition{Title: "Weyward", ISBN: isbnA})
	e.search("weyward")
	e.list(0)
	e.ol.SetSearch(bookstest.SearchDoc{Title: "Weyward", Authors: []string{"Emilia Hart"}, ISBNs: []string{isbnB}, Work: "OL1W", Editions: 2})
	e.search("hart")
	e.ol.FailWith(http.StatusServiceUnavailable)
	e.wantRequests(1, "a list with a new count", func() {
		if old, _ := e.list(0); len(old) != 1 || old[0].ISBN13 != isbnA {
			t.Errorf("the kept list = %+v", old)
		}
	})
	e.ol.FailWith(0)

	// The list grows, and shrinks again.
	e.ol.SetWorkEditions("OL1W", bookstest.WorkEdition{Title: "New", ISBN: isbnB}, bookstest.WorkEdition{Title: "Weyward", ISBN: isbnA})
	e.wantRequests(1, "a longer list", func() { e.list(0); e.list(0) })
	if _, err := e.db.ExecContext(t.Context(), `UPDATE openlibrary_editions SET fetched_at = $1`, time.Now().AddDate(-2, 0, 0)); err != nil {
		t.Fatal(err)
	}
	e.ol.SetWorkEditions("OL1W", bookstest.WorkEdition{Title: "New", ISBN: isbnB})
	e.wantRequests(1, "a shorter list", func() {
		e.list(0)
		if got, more := e.list(0); len(got) != 1 || more {
			t.Errorf("the shorter list = %+v, more %v", got, more)
		}
	})
}

// An edition of two works stays in both lists. Which authors it has is then
// unclear, so it is looked up.
func TestEditionOfTwoWorks(t *testing.T) {
	both := bookstest.WorkEdition{Title: "Two in one", ISBN: isbnA}
	e := newKeptEnv(t, both)
	e.ol.SetSearch(
		bookstest.SearchDoc{Title: "One", Authors: []string{"A. Writer"}, ISBNs: []string{isbnB}, Work: "OL1W", Editions: 1},
		bookstest.SearchDoc{Title: "Two", Authors: []string{"B. Writer"}, ISBNs: []string{isbnC}, Work: "OL2W", Editions: 1})
	e.ol.SetWorkEditions("OL2W", both)
	e.ol.AddEdition(isbnA, bookstest.Edition{Title: "Two in one", Authors: []string{"A. Writer", "B. Writer"}})
	e.search("in one")
	lists := func() {
		for _, work := range []string{"OL1W", "OL2W"} {
			if _, _, err := e.svc.OpenLibraryEditions(t.Context(), work, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	e.wantRequests(2, "both lists", lists)
	e.wantRequests(0, "both lists again", lists)
	e.wantRequests(1, "the lookup", func() {
		if b, _, err := e.svc.Lookup(t.Context(), isbnA); err != nil || len(b.Authors) != 2 {
			t.Errorf("stored %+v, %v", b, err)
		}
	})
}
