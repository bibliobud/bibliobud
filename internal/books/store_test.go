package books_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/books/bookstest"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
)

const cover = "https://covers.openlibrary.org/b/id/123-M.jpg"

func TestAddAndGet(t *testing.T) {
	db := dbtest.Open(t)
	svc, _ := bookstest.NewService(t, db)
	ctx := context.Background()

	b, err := svc.Add(ctx, books.NewBook{
		ISBN: "0-14-032872-6", Title: "  Fantastic Mr Fox ", Authors: []string{"Roald Dahl", " ", "Quentin <Blake>"},
		Publisher: "Puffin", PublishedYear: 1988, PageCount: 96, Source: books.SourceManual,
	})
	if err != nil {
		t.Fatal(err)
	}
	if b.ID == 0 || b.ISBN13 != "9780140328721" || b.Title != "Fantastic Mr Fox" || b.CreatedAt.IsZero() {
		t.Errorf("Add returned %+v", b)
	}
	if want := []string{"Roald Dahl", "Quentin <Blake>"}; !reflect.DeepEqual(b.Authors, want) {
		t.Errorf("authors = %q, want %q", b.Authors, want)
	}

	got, err := svc.ByID(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	got.CreatedAt, b.CreatedAt = time.Time{}, time.Time{}
	if !reflect.DeepEqual(got, b) {
		t.Errorf("ByID = %+v, want %+v", got, b)
	}
	if got, err := svc.ByISBN(ctx, "9780140328721"); err != nil || got.ID != b.ID {
		t.Errorf("ByISBN = %+v, %v", got, err)
	}
	if _, err := svc.ByID(ctx, b.ID+1); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("ByID(unknown) err = %v", err)
	}
	if _, err := svc.ByISBN(ctx, "9780000000002"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("ByISBN(unknown) err = %v", err)
	}

	// Same ISBN again: never overwritten.
	_, err = svc.Add(ctx, books.NewBook{ISBN: "9780140328721", Title: "Other", Source: books.SourceManual})
	var exists *books.ExistsError
	if !errors.As(err, &exists) || exists.ID != b.ID {
		t.Errorf("duplicate Add err = %v, want ExistsError{%d}", err, b.ID)
	}
	// Nor does it leave a work without editions.
	var works int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM works`).Scan(&works); err != nil || works != 1 {
		t.Errorf("%d works, %v; want 1", works, err)
	}
	if got, _ := svc.ByID(ctx, b.ID); got.Title != "Fantastic Mr Fox" {
		t.Errorf("title changed to %q", got.Title)
	}

	// Books without an ISBN never collide, and unknown numbers are null.
	for range 2 {
		nb, err := svc.Add(ctx, books.NewBook{Title: "No ISBN", Source: books.SourceManual})
		if err != nil {
			t.Fatal(err)
		}
		if nb.ISBN13 != "" || nb.PublishedYear != 0 || nb.PageCount != 0 || len(nb.Authors) != 0 {
			t.Errorf("no-ISBN book = %+v", nb)
		}
	}
}

func TestAddValidation(t *testing.T) {
	svc, _ := bookstest.NewService(t, dbtest.Open(t))
	ok := books.NewBook{Title: "T", Source: books.SourceManual}
	tests := []struct {
		field string
		edit  func(*books.NewBook)
	}{
		{"isbn", func(b *books.NewBook) { b.ISBN = "123" }},
		{"title", func(b *books.NewBook) { b.Title = "  " }},
		{"title", func(b *books.NewBook) { b.Title = strings.Repeat("é", books.MaxTitleLen+1) }},
		{"authors", func(b *books.NewBook) { b.Authors = []string{strings.Repeat("a", books.MaxAuthorLen+1)} }},
		{"authors", func(b *books.NewBook) { b.Authors = make([]string, books.MaxAuthors+1); fill(b.Authors) }},
		{"publisher", func(b *books.NewBook) { b.Publisher = strings.Repeat("p", books.MaxPublisherLen+1) }},
		{"published_year", func(b *books.NewBook) { b.PublishedYear = -1 }},
		{"published_year", func(b *books.NewBook) { b.PublishedYear = time.Now().Year() + 2 }},
		{"page_count", func(b *books.NewBook) { b.PageCount = -5 }},
		{"page_count", func(b *books.NewBook) { b.PageCount = books.MaxPageCount + 1 }},
		{"cover_url", func(b *books.NewBook) { b.CoverURL = "https://evil.example/x.jpg" }},
		{"cover_url", func(b *books.NewBook) { b.CoverURL = cover + "?x=1" }},
		{"cover_url", func(b *books.NewBook) { b.CoverURL = "https://covers.openlibrary.org/a/id/1-M.jpg" }},
		{"cover_url", func(b *books.NewBook) {
			b.CoverURL = "https://covers.openlibrary.org/b/id/" + strings.Repeat("1", 40000) + "-M.jpg"
		}},
		{"source", func(b *books.NewBook) { b.Source = "amazon" }},
	}
	for _, tt := range tests {
		nb := ok
		tt.edit(&nb)
		_, err := svc.Add(context.Background(), nb)
		var verr *books.ValidationError
		if !errors.As(err, &verr) || verr.Field != tt.field {
			t.Errorf("%s: err = %v, want ValidationError on %s", tt.field, err, tt.field)
		}
	}
	if _, err := svc.Add(context.Background(), ok); err != nil {
		t.Errorf("valid book: %v", err)
	}
}

func fill(s []string) {
	for i := range s {
		s[i] = "x"
	}
}

func TestSearch(t *testing.T) {
	svc, _ := bookstest.NewService(t, dbtest.Open(t))
	ctx := context.Background()
	add := func(isbn, title string, authors ...string) {
		t.Helper()
		if _, err := svc.Add(ctx, books.NewBook{ISBN: isbn, Title: title, Authors: authors, Source: books.SourceManual}); err != nil {
			t.Fatal(err)
		}
	}
	add("9780140328721", "Fantastic Mr Fox", "Roald Dahl")
	add("", "The BFG", "Roald Dahl")
	add("", "Dune", "Frank Herbert")
	add("", "100% Pure_Fun", "Anon")
	add("", "100 Pure Fun", "Anon")
	add("", "Äpfel und Birnen", "Ödön")

	titles := func(q string) []string {
		t.Helper()
		bs, err := svc.Search(ctx, q, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, b := range bs {
			out = append(out, b.Title)
		}
		return out
	}
	tests := []struct {
		q    string
		want []string
	}{
		{"dahl", []string{"Fantastic Mr Fox", "The BFG"}},
		{"DAHL fox", []string{"Fantastic Mr Fox"}},
		{"herbert dahl", []string{}},
		{"0140328726", []string{"Fantastic Mr Fox"}},
		{"978-0-14-032872-1", []string{"Fantastic Mr Fox"}},
		{"100%", []string{"100% Pure_Fun"}},
		{"pure_fun", []string{"100% Pure_Fun"}},
		{"äpfel", []string{}}, // SQLite's lower() folds ASCII only
		{"Äpfel", []string{"Äpfel und Birnen"}},
		{"Ödön", []string{"Äpfel und Birnen"}},
		{"   ", []string{}},
		{`"`, []string{}},
		{`[DAHL],`, []string{"Fantastic Mr Fox", "The BFG"}},
	}
	for _, tt := range tests {
		if got := titles(tt.q); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Search(%q) = %q, want %q", tt.q, got, tt.want)
		}
	}
	if bs, _ := svc.Search(ctx, "dahl", 1); len(bs) != 1 {
		t.Errorf("limit 1 returned %d", len(bs))
	}
}

func TestLookup(t *testing.T) {
	svc, ol := bookstest.NewService(t, dbtest.Open(t))
	ctx := context.Background()
	// Filed under the ISBN-10 only, as older editions often are.
	ol.AddEdition("0140328726", bookstest.Edition{
		Title: "Fantastic Mr. Fox", Authors: []string{"Roald Dahl"}, Publisher: "Puffin",
		PublishDate: "October 1, 1988", Pages: 96, CoverID: 123,
	})

	b, created, err := svc.Lookup(ctx, "978-0140328721")
	if err != nil || !created {
		t.Fatalf("Lookup = %+v, %v, %v", b, created, err)
	}
	want := books.Book{
		ID: b.ID, WorkID: b.WorkID, ISBN13: "9780140328721", Title: "Fantastic Mr. Fox", Authors: []string{"Roald Dahl"},
		Publisher: "Puffin", PublishedYear: 1988, PageCount: 96, CoverURL: cover,
		Source: books.SourceOpenLibrary, CreatedAt: b.CreatedAt,
	}
	if !reflect.DeepEqual(b, want) {
		t.Errorf("Lookup = %+v\nwant %+v", b, want)
	}
	if ua, _ := ol.LastUserAgent.Load().(string); ua != books.UserAgent {
		t.Errorf("User-Agent = %q", ua)
	}

	// The second lookup is local.
	n := ol.Requests.Load()
	again, created, err := svc.Lookup(ctx, "0140328726")
	if err != nil || created || again.ID != b.ID {
		t.Errorf("second Lookup = %+v, %v, %v", again, created, err)
	}
	if ol.Requests.Load() != n {
		t.Error("second lookup asked Open Library")
	}

	if _, _, err := svc.Lookup(ctx, "9780000000002"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("unknown ISBN err = %v", err)
	}
	if _, _, err := svc.Lookup(ctx, "12345"); !errors.Is(err, books.ErrInvalidISBN) {
		t.Errorf("bad ISBN err = %v", err)
	}
	// An unknown ISBN is remembered: asking again doesn't reach Open Library.
	n = ol.Requests.Load()
	if _, _, err := svc.Lookup(ctx, "9780000000002"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("unknown ISBN again err = %v", err)
	}
	if ol.Requests.Load() != n {
		t.Error("unknown ISBN was asked for again")
	}
	ol.FailWith(http.StatusServiceUnavailable)
	if _, _, err := svc.Lookup(ctx, "9780306406157"); !errors.Is(err, books.ErrUnavailable) {
		t.Errorf("Open Library down err = %v", err)
	}
	// A stored book is still found while Open Library is down.
	if _, _, err := svc.Lookup(ctx, "9780140328721"); err != nil {
		t.Errorf("cached lookup while down: %v", err)
	}
}

func TestLookupSanitizes(t *testing.T) {
	svc, ol := bookstest.NewService(t, dbtest.Open(t))
	ol.AddEdition("9780000000002", bookstest.Edition{
		Title: strings.Repeat("t", books.MaxTitleLen+10), Authors: []string{" ", "A"},
		PublishDate: "3021", Pages: -1, CoverID: -1,
	})
	b, _, err := svc.Lookup(context.Background(), "9780000000002")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Title) != books.MaxTitleLen || b.PublishedYear != 0 || b.PageCount != 0 || b.CoverURL != "" ||
		!reflect.DeepEqual(b.Authors, []string{"A"}) {
		t.Errorf("sanitized book = %+v", b)
	}

	ol.AddEdition("9780306406157", bookstest.Edition{Title: "  "})
	if _, _, err := svc.Lookup(context.Background(), "9780306406157"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("untitled edition err = %v", err)
	}
}

func TestLookupTimeout(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(block) })
	svc, err := books.New(dbtest.Open(t), books.Options{
		OpenLibraryURL: srv.URL,
		HTTPClient:     &http.Client{Timeout: 50 * time.Millisecond}, // sooner than our own
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Lookup(context.Background(), "9780140328721"); !errors.Is(err, books.ErrUnavailable) {
		t.Errorf("timeout err = %v", err)
	}
}

// resultsJSON is what callers can see of results, to compare them.
func resultsJSON(t *testing.T, results []books.Result) string {
	t.Helper()
	b, err := json.Marshal(results)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSearchOpenLibrary(t *testing.T) {
	svc, ol := bookstest.NewService(t, dbtest.Open(t))
	ol.SetSearch(
		bookstest.SearchDoc{Title: "Fantastic Mr Fox", Authors: []string{"Roald Dahl"},
			ISBNs: []string{"junk", "0140328726"}, Publisher: "Puffin", PublishDate: "Sep 01, 2009", CoverID: 42,
			Work: "OL45804W", Editions: 3},
		bookstest.SearchDoc{Title: "No ISBN"},
		bookstest.SearchDoc{Title: "Duplicate", ISBNs: []string{"9780140328721"}},
		bookstest.SearchDoc{Title: "Second", ISBNs: []string{"9780306406157"}},
	)
	got, err := svc.SearchOpenLibrary(context.Background(), "fox", 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []books.Result{
		{ISBN13: "9780140328721", Title: "Fantastic Mr Fox", Authors: []string{"Roald Dahl"}, Publisher: "Puffin",
			PublishedYear: 2009, CoverURL: "https://covers.openlibrary.org/b/id/42-M.jpg", Work: "OL45804W", Editions: 3},
		{ISBN13: "9780306406157", Title: "Second"},
	}
	if resultsJSON(t, got) != resultsJSON(t, want) {
		t.Errorf("SearchOpenLibrary = %+v\nwant %+v", got, want)
	}
	if q := ol.LastSearch.Load(); q != "fox isbn:*" {
		t.Errorf("searched for %q", q)
	}
	if got, _ := svc.SearchOpenLibrary(context.Background(), "fox", 1); len(got) != 1 {
		t.Errorf("limit 1 returned %d", len(got))
	}
	ol.FailWith(http.StatusInternalServerError)
	if _, err := svc.SearchOpenLibrary(context.Background(), "dahl", 0); !errors.Is(err, books.ErrUnavailable) {
		t.Errorf("down err = %v", err)
	}
}

func TestOpenLibraryEditions(t *testing.T) {
	svc, ol := bookstest.NewService(t, dbtest.Open(t))
	editions := []bookstest.WorkEdition{
		{Title: "Fantastic Mr Fox", ISBN: "0140328726", Publisher: "Puffin", PublishDate: "October 1, 1988", Pages: 96, Format: " Paperback ", CoverID: 42},
		{Title: "Der fantastische Mr. Fox", Pages: -1, CoverID: -1},
	}
	for len(editions) < books.EditionsPageSize+1 {
		editions = append(editions, bookstest.WorkEdition{Title: "More"})
	}
	ol.SetWorkEditions("OL45804W", editions...)

	got, more, err := svc.OpenLibraryEditions(t.Context(), "OL45804W", 0)
	if err != nil || !more || len(got) != books.EditionsPageSize {
		t.Fatalf("first page: %d editions, more %v, %v", len(got), more, err)
	}
	want := []books.Result{
		{ISBN13: "9780140328721", Title: "Fantastic Mr Fox", Publisher: "Puffin", PublishedYear: 1988, PageCount: 96,
			Format: "Paperback", CoverURL: "https://covers.openlibrary.org/b/id/42-M.jpg", Work: "OL45804W"},
		{Title: "Der fantastische Mr. Fox", Work: "OL45804W"},
	}
	if resultsJSON(t, got[:2]) != resultsJSON(t, want) {
		t.Errorf("editions = %+v\nwant %+v", got[:2], want)
	}
	for offset, n := range map[int]int{books.EditionsPageSize: 1, 1000: 0} {
		if got, more, err := svc.OpenLibraryEditions(t.Context(), "OL45804W", offset); err != nil || more || len(got) != n {
			t.Errorf("from %d: %d editions, more %v, %v; want %d", offset, len(got), more, err, n)
		}
	}

	if _, _, err := svc.OpenLibraryEditions(t.Context(), "OL1W", 0); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("unknown work err = %v", err)
	}
	before := ol.Requests.Load()
	for _, bad := range []string{"", "OL1M", "../search", "OL1W/x"} {
		if _, _, err := svc.OpenLibraryEditions(t.Context(), bad, 0); !errors.Is(err, books.ErrNotFound) {
			t.Errorf("work %q err = %v", bad, err)
		}
	}
	if ol.Requests.Load() != before {
		t.Error("a bad work id reached Open Library")
	}
	ol.FailWith(http.StatusServiceUnavailable)
	if _, _, err := svc.OpenLibraryEditions(t.Context(), "OL45804W", 0); !errors.Is(err, books.ErrBusy) {
		t.Errorf("busy err = %v", err)
	}
}

func TestOpenLibraryBackoffAndStats(t *testing.T) {
	svc, ol := bookstest.NewService(t, dbtest.Open(t))
	ctx := context.Background()
	ol.AddEdition("9780140328721", bookstest.Edition{Title: "Fantastic Mr. Fox"})
	if _, _, err := svc.Lookup(ctx, "9780140328721"); err != nil {
		t.Fatal(err)
	}

	// A 429 makes us stop asking for Retry-After.
	ol.FailWithRetryAfter(http.StatusTooManyRequests, "30")
	if _, err := svc.SearchOpenLibrary(ctx, "fox", 0); !errors.Is(err, books.ErrUnavailable) {
		t.Fatalf("429 err = %v", err)
	}
	ol.FailWith(0)
	n := ol.Requests.Load()
	if _, _, err := svc.Lookup(ctx, "9780306406157"); !errors.Is(err, books.ErrUnavailable) {
		t.Errorf("lookup during backoff err = %v", err)
	}
	if ol.Requests.Load() != n {
		t.Error("a request was sent during the backoff")
	}

	if got, want := statsLine(svc), " total=3 books.busy=1 books.ok=1 search.busy=1 "; !strings.Contains(got, want) {
		t.Errorf("stats %q lack %q", got, want)
	}
}

func TestContact(t *testing.T) {
	for _, bad := range []string{"x", "Admin <a@b.org>", "a@b.org (me)", "a@b.org\r\nX: y", "a b@c.org"} {
		if err := books.ValidateContact(bad); err == nil {
			t.Errorf("ValidateContact(%q) = nil", bad)
		}
	}
	for _, ok := range []string{"", "admin@example.org"} {
		if err := books.ValidateContact(ok); err != nil {
			t.Errorf("ValidateContact(%q) = %v", ok, err)
		}
	}

	db := dbtest.Open(t)
	if _, err := books.New(db, books.Options{Contact: "Admin <admin@example.org>"}); err == nil {
		t.Error("New accepted a contact that is not a bare address")
	}

	ol := bookstest.NewOpenLibrary(t)
	ol.SetSearch()
	opts := books.Options{OpenLibraryURL: ol.URL, HTTPClient: ol.Client(), RequestInterval: time.Nanosecond}
	anon, err := books.New(db, opts)
	if err != nil {
		t.Fatal(err)
	}
	opts.Contact = "admin@example.org"
	named, err := books.New(db, opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		svc  *books.Service
		want string
	}{
		{named, strings.TrimSuffix(books.UserAgent, ")") + "; contact: admin@example.org)"},
		{anon, books.UserAgent},
	} {
		if _, err := tt.svc.SearchOpenLibrary(context.Background(), "fox", 0); err != nil {
			t.Fatal(err)
		}
		if ua, _ := ol.LastUserAgent.Load().(string); ua != tt.want {
			t.Errorf("User-Agent = %q, want %q", ua, tt.want)
		}
	}
}

// TestServicesIndependent checks that two Services share no Open Library
// state: the process shares one by building one.
func TestServicesIndependent(t *testing.T) {
	db := dbtest.Open(t)
	a, ol := bookstest.NewService(t, db)
	b, err := books.New(db, books.Options{OpenLibraryURL: ol.URL, HTTPClient: ol.Client(), RequestInterval: time.Nanosecond})
	if err != nil {
		t.Fatal(err)
	}
	ol.FailWithRetryAfter(http.StatusTooManyRequests, "60")
	if _, err := a.SearchOpenLibrary(context.Background(), "fox", 0); !errors.Is(err, books.ErrUnavailable) {
		t.Fatalf("429 err = %v", err)
	}
	ol.FailWith(0)
	ol.SetSearch()
	if _, err := b.SearchOpenLibrary(context.Background(), "fox", 0); err != nil {
		t.Errorf("b was throttled by a's backoff: %v", err)
	}
	if got, want := statsLine(b), " total=1 search.ok=1 "; !strings.Contains(got, want) {
		t.Errorf("b's stats %q lack %q: want only its own search", got, want)
	}
}

// statsLine is what svc.LogStats logs.
func statsLine(svc *books.Service) string {
	var b strings.Builder
	svc.LogStats(slog.New(slog.NewTextHandler(&b, nil)))
	return b.String()
}

func TestLogStats(t *testing.T) {
	svc, ol := bookstest.NewService(t, dbtest.Open(t))
	ol.AddEdition("9780140328721", bookstest.Edition{Title: "Fantastic Mr. Fox"})
	if line := statsLine(svc); line != "" {
		t.Errorf("idle service logged: %q", line)
	}
	if _, _, err := svc.Lookup(context.Background(), "9780140328721"); err != nil {
		t.Fatal(err)
	}
	line := statsLine(svc)
	for _, want := range []string{"open library traffic", "base=" + ol.URL + " ", "total=1", "books.ok=1", "books.latency_max_ms="} {
		if !strings.Contains(line, want) {
			t.Errorf("summary %q lacks %q", line, want)
		}
	}
	if line := statsLine(svc); line != "" {
		t.Errorf("quiet period logged: %q", line)
	}
}
