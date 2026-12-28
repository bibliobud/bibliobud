// Package bookstest provides a fake Open Library for tests, so no test
// touches the real network.
package bookstest

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/books"
)

// Edition is what the fake Read API (/api/volumes) returns for an ISBN.
type Edition struct {
	Title       string
	Authors     []string
	Publisher   string
	PublishDate string
	Pages       int
	CoverID     int64 // 0 for none

	// Work is the work's key without "/works/", or "". WorkAuthors are the
	// authors on the work, if they differ from the edition's.
	Work        string
	WorkAuthors []string
}

// SearchDoc is one work in a fake /search.json response; its single
// edition carries ISBNs.
type SearchDoc struct {
	Title       string
	Authors     []string
	ISBNs       []string
	Publisher   string
	PublishDate string
	CoverID     int64
	Work        string // without "/works/"
	Editions    int    // how many the work has
	WorkTitle   string // if it differs from the edition's
}

// WorkEdition is an edition in a work's list of editions. The real list has
// no author names either, only their ids.
type WorkEdition struct {
	Title       string
	Authors     []string
	OtherWorks  []string // without "/works/", for an edition of several works
	ISBN        string   // ISBN-10 or ISBN-13, or "" for none
	Publisher   string
	PublishDate string
	Pages       int
	Format      string
	CoverID     int64
}

// OpenLibrary is a fake Open Library server.
type OpenLibrary struct {
	*httptest.Server

	mu       sync.Mutex
	editions map[string]Edition // by ISBN
	docs     []SearchDoc
	works    map[string][]WorkEdition // keyed by path
	status   int                      // when non-zero, every request answers this status
	retry    string                   // Retry-After sent with status, if any

	// Requests counts requests served, and LastUserAgent is the most
	// recent User-Agent header.
	Requests      atomic.Int64
	LastUserAgent atomic.Value
	// LastSearch is the q of the most recent search.
	LastSearch atomic.Value
}

// NewOpenLibrary starts a fake Open Library, closed when t ends.
func NewOpenLibrary(t testing.TB) *OpenLibrary {
	t.Helper()
	o := &OpenLibrary{editions: map[string]Edition{}, works: map[string][]WorkEdition{}}
	o.Server = httptest.NewServer(http.HandlerFunc(o.serve))
	t.Cleanup(o.Close)
	return o
}

// NewService returns a books service on db backed by a new fake Open
// Library. Its rate limit is a nanosecond, so tests don't wait.
func NewService(t testing.TB, db *sql.DB) (*books.Service, *OpenLibrary) {
	t.Helper()
	o := NewOpenLibrary(t)
	svc, err := books.New(db, books.Options{
		OpenLibraryURL: o.URL, HTTPClient: o.Client(), RequestInterval: time.Nanosecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc, o
}

// AddEdition makes isbn (as Open Library files it: ISBN-10 or ISBN-13)
// known.
func (o *OpenLibrary) AddEdition(isbn string, e Edition) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.editions[isbn] = e
}

// SetSearch sets the works every search returns.
func (o *OpenLibrary) SetSearch(docs ...SearchDoc) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.docs = docs
}

// SetWorkEditions sets the editions listed for a work.
func (o *OpenLibrary) SetWorkEditions(work string, editions ...WorkEdition) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.works["/works/"+work+"/editions.json"] = editions
}

// FailWith makes every request answer status; 0 restores normal answers.
func (o *OpenLibrary) FailWith(status int) {
	o.FailWithRetryAfter(status, "")
}

// FailWithRetryAfter makes every request answer status, with a
// Retry-After header of retryAfter unless it is "".
func (o *OpenLibrary) FailWithRetryAfter(status int, retryAfter string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.status = status
	o.retry = retryAfter
}

// id makes the id of an edition ("M") or an author ("A") from what tells it
// apart: a valid ISBN, or a name.
func id(s, kind string) string {
	if isbn, err := books.NormalizeISBN(s); err == nil {
		return "OL" + isbn + kind
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return fmt.Sprintf("OL%d%s", h.Sum32(), kind)
}

func (o *OpenLibrary) serve(w http.ResponseWriter, r *http.Request) {
	o.Requests.Add(1)
	o.LastUserAgent.Store(r.UserAgent())
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.status != 0 {
		if o.retry != "" {
			w.Header().Set("Retry-After", o.retry)
		}
		http.Error(w, "fake failure", o.status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if isbn, ok := strings.CutPrefix(r.URL.Path, "/api/volumes/brief/isbn/"); ok {
		o.serveEdition(w, strings.TrimSuffix(isbn, ".json"))
		return
	}
	switch r.URL.Path {
	case "/search.json":
		docs := []map[string]any{}
		o.LastSearch.Store(r.URL.Query().Get("q"))
		fields := strings.Split(r.URL.Query().Get("fields"), ",")
		for _, d := range o.docs {
			ed := map[string]any{"title": d.Title, "isbn": d.ISBNs}
			if len(d.ISBNs) > 0 {
				ed["key"] = "/books/" + id(d.ISBNs[0], "M")
			}
			authorKeys := []string{}
			for _, a := range d.Authors {
				authorKeys = append(authorKeys, id(a, "A"))
			}
			if d.Publisher != "" {
				ed["publisher"] = []string{d.Publisher}
			}
			if d.PublishDate != "" {
				ed["publish_date"] = []string{d.PublishDate}
			}
			if d.CoverID != 0 {
				ed["cover_i"] = d.CoverID
			}
			editions := []any{ed}
			if !slices.Contains(fields, "key") {
				editions = []any{} // as the real one does
			}
			docs = append(docs, map[string]any{
				"key": "/works/" + d.Work, "edition_count": d.Editions,
				"title": cmp.Or(d.WorkTitle, d.Title), "author_name": d.Authors, "author_key": authorKeys,
				"editions": map[string]any{"docs": editions},
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"docs": docs})
	default:
		all, ok := o.works[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"size": len(all), "entries": page(r.URL.Path, all, r.URL.Query())})
	}
}

// page is the part of a work's editions that the limit and offset ask for.
func page(path string, all []WorkEdition, q url.Values) []map[string]any {
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	entries := []map[string]any{}
	for i := offset; i < min(offset+limit, len(all)); i++ {
		e := all[i]
		entry := map[string]any{"title": e.Title, "publish_date": e.PublishDate, "physical_format": e.Format}
		entry["key"] = "/books/" + id(cmp.Or(e.ISBN, fmt.Sprint(path, i)), "M")
		authors := []map[string]string{}
		for _, a := range e.Authors {
			authors = append(authors, map[string]string{"key": "/authors/" + id(a, "A")})
		}
		entry["authors"] = authors
		works := []map[string]string{{"key": strings.TrimSuffix(path, "/editions.json")}}
		for _, w := range e.OtherWorks {
			works = append(works, map[string]string{"key": "/works/" + w})
		}
		entry["works"] = works
		if e.Pages != 0 {
			entry["number_of_pages"] = e.Pages
		}
		if e.Publisher != "" {
			entry["publishers"] = []string{e.Publisher}
		}
		if e.CoverID != 0 {
			entry["covers"] = []int64{e.CoverID}
		}
		if len(e.ISBN) == 10 {
			entry["isbn_10"] = []string{e.ISBN}
		} else if e.ISBN != "" {
			entry["isbn_13"] = []string{e.ISBN}
		}
		entries = append(entries, entry)
	}
	return entries
}

// serveEdition answers like the real one: it finds an edition filed under
// the ISBN-10 too, and sends [] if there is none.
func (o *OpenLibrary) serveEdition(w http.ResponseWriter, isbn string) {
	e, ok := o.editions[isbn]
	if isbn10, has10 := books.ISBN10(isbn); !ok && has10 {
		e, ok = o.editions[isbn10]
	}
	if !ok {
		_, _ = w.Write([]byte("[]"))
		return
	}
	names := func(authors []string) []map[string]string {
		var out []map[string]string
		for _, a := range authors {
			out = append(out, map[string]string{"name": a})
		}
		return out
	}
	details := map[string]any{
		"title": e.Title, "authors": names(e.Authors),
		"publish_date": e.PublishDate, "number_of_pages": e.Pages,
	}
	if e.Publisher != "" {
		details["publishers"] = []string{e.Publisher}
	}
	if e.CoverID != 0 {
		details["covers"] = []int64{e.CoverID}
	}
	if e.Work != "" {
		details["works"] = []map[string]string{{"key": "/works/" + e.Work}}
	}
	workAuthors := e.WorkAuthors
	if workAuthors == nil {
		workAuthors = e.Authors
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"records": map[string]any{"/books/OL1M": map[string]any{
		"data":    map[string]any{"authors": names(workAuthors)},
		"details": map[string]any{"details": details},
	}}})
}
