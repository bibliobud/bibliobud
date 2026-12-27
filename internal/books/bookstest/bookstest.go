// Package bookstest provides a fake Open Library for tests, so no test
// touches the real network.
package bookstest

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/books"
)

// Edition is what the fake /api/books endpoint returns for an ISBN key.
type Edition struct {
	Title       string
	Authors     []string
	Publisher   string
	PublishDate string
	Pages       int
	CoverID     int64 // 0 for none

	// Work is the work's key without "/works/", or "". WorkAuthors are the
	// authors on the work, which a search for the ISBN answers with.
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
}

// OpenLibrary is a fake Open Library server.
type OpenLibrary struct {
	*httptest.Server

	mu       sync.Mutex
	editions map[string]Edition // keyed "ISBN:<isbn>"
	docs     []SearchDoc
	status   int    // when non-zero, every request answers this status
	retry    string // Retry-After sent with status, if any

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
	o := &OpenLibrary{editions: map[string]Edition{}}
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
	o.editions["ISBN:"+isbn] = e
}

// SetSearch sets the works every search returns.
func (o *OpenLibrary) SetSearch(docs ...SearchDoc) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.docs = docs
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
	switch r.URL.Path {
	case "/api/books":
		out := map[string]any{}
		for _, key := range strings.Split(r.URL.Query().Get("bibkeys"), ",") {
			e, ok := o.editions[key]
			if !ok {
				continue
			}
			var authors []map[string]string
			for _, a := range e.Authors {
				authors = append(authors, map[string]string{"name": a})
			}
			ed := map[string]any{
				"title": e.Title, "authors": authors,
				"publish_date": e.PublishDate, "number_of_pages": e.Pages,
			}
			if e.Publisher != "" {
				ed["publishers"] = []string{e.Publisher}
			}
			if e.CoverID != 0 {
				ed["covers"] = []int64{e.CoverID}
			}
			if e.Work != "" {
				ed["works"] = []map[string]string{{"key": "/works/" + e.Work}}
			}
			out[key] = map[string]any{"details": ed}
		}
		_ = json.NewEncoder(w).Encode(out)
	case "/search.json":
		docs := []map[string]any{}
		o.LastSearch.Store(r.URL.Query().Get("q"))
		if isbn, ok := strings.CutPrefix(r.URL.Query().Get("q"), "isbn:"); ok {
			if e, ok := o.editions["ISBN:"+isbn]; ok {
				docs = append(docs, map[string]any{"author_name": e.WorkAuthors})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"docs": docs})
			return
		}
		for _, d := range o.docs {
			ed := map[string]any{"title": d.Title, "isbn": d.ISBNs}
			if d.Publisher != "" {
				ed["publisher"] = []string{d.Publisher}
			}
			if d.PublishDate != "" {
				ed["publish_date"] = []string{d.PublishDate}
			}
			if d.CoverID != 0 {
				ed["cover_i"] = d.CoverID
			}
			docs = append(docs, map[string]any{
				"title": d.Title, "author_name": d.Authors,
				"editions": map[string]any{"docs": []any{ed}},
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"docs": docs})
	default:
		http.NotFound(w, r)
	}
}
