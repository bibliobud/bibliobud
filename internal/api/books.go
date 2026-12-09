package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bibliobud/bibliobud/internal/books"
)

// maxBookBody bounds the manual-entry request body.
const maxBookBody = 64 << 10

// bookJSON is a book as the API shows it. Unknown values are null: an
// ISBN, year or page count. id is null only for Open Library search
// results, which are not stored.
type bookJSON struct {
	ID            *int64     `json:"id"`
	ISBN13        *string    `json:"isbn13"`
	Title         string     `json:"title"`
	Authors       []string   `json:"authors"`
	Publisher     string     `json:"publisher"`
	PublishedYear *int       `json:"published_year"`
	PageCount     *int       `json:"page_count"`
	CoverURL      string     `json:"cover_url"`
	Source        string     `json:"source"`
	CreatedAt     *time.Time `json:"created_at"`
}

func newBookJSON(b books.Book) bookJSON {
	j := bookJSON{
		ID: &b.ID, ISBN13: optString(b.ISBN13), Title: b.Title, Authors: b.Authors,
		Publisher: b.Publisher, PublishedYear: optInt(b.PublishedYear), PageCount: optInt(b.PageCount),
		CoverURL: b.CoverURL, Source: b.Source, CreatedAt: &b.CreatedAt,
	}
	if j.Authors == nil {
		j.Authors = []string{}
	}
	return j
}

func newResultJSON(r books.Result) bookJSON {
	j := bookJSON{
		ISBN13: optString(r.ISBN13), Title: r.Title, Authors: r.Authors, Publisher: r.Publisher,
		PublishedYear: optInt(r.PublishedYear), CoverURL: r.CoverURL, Source: books.SourceOpenLibrary,
	}
	if j.Authors == nil {
		j.Authors = []string{}
	}
	return j
}

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func optInt(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

// lookupISBN handles GET /books/isbn/{isbn}: the stored book, or else
// Open Library's, which is then stored. ISBN-10 and hyphens are accepted.
//
//	GET /api/v1/books/isbn/0-14-032872-6
//
//	200 OK
//	{"id": 1, "isbn13": "9780140328721", "title": "Fantastic Mr. Fox",
//	 "authors": ["Roald Dahl"], "publisher": "Puffin", "published_year": 1988,
//	 "page_count": 96, "cover_url": "https://covers.openlibrary.org/…",
//	 "source": "openlibrary", "created_at": "…"}
//
// Errors: 400 invalid_isbn, 404 not_found (Open Library doesn't know it
// either), 502 upstream_unavailable (enter the book by hand instead).
func (a *API) lookupISBN(w http.ResponseWriter, r *http.Request) {
	b, _, err := a.books.Lookup(r.Context(), r.PathValue("isbn"))
	switch {
	case errors.Is(err, books.ErrInvalidISBN):
		a.writeError(w, http.StatusBadRequest, "invalid_isbn", "isbn must be a valid ISBN-10 or ISBN-13")
	case errors.Is(err, books.ErrNotFound):
		a.writeError(w, http.StatusNotFound, "not_found", "no book with this ISBN here or on Open Library; add it with POST /books")
	case errors.Is(err, books.ErrUnavailable):
		a.log.Warn("open library lookup failed", "err", err)
		a.writeError(w, http.StatusBadGateway, "upstream_unavailable", "Open Library is unavailable; try again later or add the book with POST /books")
	case err != nil:
		a.serverError(w, r, err)
	default:
		a.writeJSON(w, http.StatusOK, newBookJSON(b))
	}
}

// searchBooks handles GET /books/search?q=&source=&limit=.
//
// source is "local" (the default: stored books) or "openlibrary". Open
// Library results have "id": null and are not stored; look one up by its
// isbn13 to store it. limit is 1 to 50 (default 20). There is one page:
// next_cursor is always null.
//
//	GET /api/v1/books/search?q=dahl
//
//	200 OK
//	{"items": [{"id": 1, "title": "Fantastic Mr. Fox", …}], "next_cursor": null}
//
// Errors: 400 missing_query, invalid_source or invalid_limit; 502
// upstream_unavailable for an Open Library search.
func (a *API) searchBooks(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	q := strings.TrimSpace(query.Get("q"))
	if q == "" {
		a.writeError(w, http.StatusBadRequest, "missing_query", "q is required")
		return
	}
	limit := 0
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > books.MaxSearchLimit {
			a.writeError(w, http.StatusBadRequest, "invalid_limit", fmt.Sprintf("limit must be from 1 to %d", books.MaxSearchLimit))
			return
		}
		limit = n
	}
	switch query.Get("source") {
	case "", "local":
		found, err := a.books.Search(r.Context(), q, limit)
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		items := make([]bookJSON, len(found))
		for i, b := range found {
			items[i] = newBookJSON(b)
		}
		a.writeJSON(w, http.StatusOK, newList(items, ""))
	case "openlibrary":
		found, err := a.books.SearchOpenLibrary(r.Context(), q, limit)
		if errors.Is(err, books.ErrUnavailable) {
			a.log.Warn("open library search failed", "err", err)
			a.writeError(w, http.StatusBadGateway, "upstream_unavailable", "Open Library is unavailable; try again later")
			return
		}
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		items := make([]bookJSON, len(found))
		for i, res := range found {
			items[i] = newResultJSON(res)
		}
		a.writeJSON(w, http.StatusOK, newList(items, ""))
	default:
		a.writeError(w, http.StatusBadRequest, "invalid_source", `source must be "local" or "openlibrary"`)
	}
}

type createBookRequest struct {
	ISBN          string   `json:"isbn"`
	Title         string   `json:"title"`
	Authors       []string `json:"authors"`
	Publisher     string   `json:"publisher"`
	PublishedYear *int     `json:"published_year"`
	PageCount     *int     `json:"page_count"`
}

// createBook handles POST /books: manual entry. Only title is required.
// Books are never changed once stored, so an ISBN that is already stored
// is a conflict, not an update.
//
//	POST /api/v1/books
//	{"isbn": "9780306406157", "title": "Notes", "authors": ["A. Writer"],
//	 "publisher": "", "published_year": 2001, "page_count": 120}
//
//	201 Created
//	{"id": 2, "isbn13": "9780306406157", "title": "Notes", …, "source": "manual"}
//
// Errors: 400 invalid_request (not JSON, or unknown fields), 422
// invalid_book (a bad field; the message names it), 409 book_exists (the
// message gives the stored book's id).
func (a *API) createBook(w http.ResponseWriter, r *http.Request) {
	var req createBookRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBookBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		a.writeError(w, http.StatusBadRequest, "invalid_request",
			`body must be JSON: {"isbn", "title", "authors", "publisher", "published_year", "page_count"}`)
		return
	}
	nb := books.NewBook{
		ISBN: req.ISBN, Title: req.Title, Authors: req.Authors, Publisher: req.Publisher,
		Source: books.SourceManual,
	}
	// 0 means unknown inside the books package; here null does, and 0 is
	// out of range.
	if req.PublishedYear != nil {
		if *req.PublishedYear == 0 {
			a.writeError(w, http.StatusUnprocessableEntity, "invalid_book", "published_year: must be a year from 1, or null")
			return
		}
		nb.PublishedYear = *req.PublishedYear
	}
	if req.PageCount != nil {
		if *req.PageCount == 0 {
			a.writeError(w, http.StatusUnprocessableEntity, "invalid_book", "page_count: must be at least 1, or null")
			return
		}
		nb.PageCount = *req.PageCount
	}
	b, err := a.books.Add(r.Context(), nb)
	var (
		verr   *books.ValidationError
		exists *books.ExistsError
	)
	switch {
	case errors.As(err, &verr):
		a.writeError(w, http.StatusUnprocessableEntity, "invalid_book", verr.Error())
	case errors.As(err, &exists):
		a.writeError(w, http.StatusConflict, "book_exists",
			fmt.Sprintf("a book with this ISBN already exists: id %d", exists.ID))
	case err != nil:
		a.serverError(w, r, err)
	default:
		a.writeJSON(w, http.StatusCreated, newBookJSON(b))
	}
}
