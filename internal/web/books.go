package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
)

type scanData struct {
	ISBN        string
	Errors      fieldErrors
	NotFound    bool   // Open Library doesn't know the ISBN either
	Unavailable string // why Open Library gave no answer, or ""; see unavailable
}

// bookForm is the add-book form's values, as typed.
type bookForm struct {
	ISBN, Title, Authors, Publisher, PublishedYear, PageCount string
}

type newBookData struct {
	Form   bookForm
	Errors fieldErrors
}

type searchData struct {
	Q           string
	Local       []library.Found // one per book, whatever its editions
	More        bool            // Local was cut off at books.MaxSearchLimit
	OpenLibrary bool            // the Open Library search was asked for
	Remote      []books.Result
	Unavailable string // as in scanData
}

// bookURL is the path of a book's page.
func bookURL(id int64) string { return "/books/" + strconv.FormatInt(id, 10) }

// unavailable says what is wrong with Open Library, for a books.ErrUnavailable.
// The page adds what the person can do instead.
func unavailable(err error) string {
	if errors.Is(err, books.ErrBusy) {
		return "Open Library is busy right now. Try again in a minute"
	}
	return "Open Library can't be reached right now. Try again later"
}

// scanPage serves GET /scan: the barcode scanner and typed-ISBN form.
// With ?isbn= it looks the book up (here, then Open Library) and
// redirects to its page.
func (s *Web) scanPage(w http.ResponseWriter, r *http.Request) {
	data := scanData{ISBN: strings.TrimSpace(r.URL.Query().Get("isbn"))}
	if data.ISBN == "" {
		s.render(w, r, http.StatusOK, "scan", data)
		return
	}
	b, _, err := s.books.Lookup(r.Context(), data.ISBN)
	switch {
	case errors.Is(err, books.ErrInvalidISBN):
		data.Errors = fieldErrors{"isbn": "That isn't a valid ISBN-10 or ISBN-13. Check the digits and try again."}
		s.render(w, r, http.StatusUnprocessableEntity, "scan", data)
	case errors.Is(err, books.ErrNotFound):
		data.NotFound = true
		s.render(w, r, http.StatusNotFound, "scan", data)
	case errors.Is(err, books.ErrUnavailable):
		s.log.Warn("open library lookup failed", "err", err)
		data.Unavailable = unavailable(err)
		s.render(w, r, http.StatusBadGateway, "scan", data)
	case err != nil:
		s.serverError(w, r, err)
	default:
		to := bookURL(b.ID)
		if r.URL.Query().Get("from") != "search" {
			to += "?from=scan"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
}

// newBookPage serves GET /books/new: the manual-entry form. ?isbn=
// prefills the ISBN, as the scan page does when a lookup finds nothing.
func (s *Web) newBookPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "book_new", newBookData{
		Form: bookForm{ISBN: strings.TrimSpace(r.URL.Query().Get("isbn"))},
	})
}

// createBook serves POST /books: add a book by hand. An ISBN that is
// already stored goes to that book instead; books are never overwritten.
func (s *Web) createBook(w http.ResponseWriter, r *http.Request) {
	if err := parseForm(w, r); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "The form could not be read.")
		return
	}
	f := bookForm{
		ISBN:          strings.TrimSpace(r.PostForm.Get("isbn")),
		Title:         strings.TrimSpace(r.PostForm.Get("title")),
		Authors:       r.PostForm.Get("authors"),
		Publisher:     strings.TrimSpace(r.PostForm.Get("publisher")),
		PublishedYear: strings.TrimSpace(r.PostForm.Get("published_year")),
		PageCount:     strings.TrimSpace(r.PostForm.Get("page_count")),
	}
	fail := func(field, msg string) {
		s.render(w, r, http.StatusUnprocessableEntity, "book_new", newBookData{Form: f, Errors: fieldErrors{field: msg}})
	}
	nb := books.NewBook{
		ISBN: f.ISBN, Title: f.Title, Publisher: f.Publisher,
		Authors: strings.Split(f.Authors, "\n"), Source: books.SourceManual,
	}
	var ok bool
	if nb.PublishedYear, ok = optionalPositive(f.PublishedYear); !ok {
		fail("published_year", "Year must be a whole number such as 1988, or left blank.")
		return
	}
	if nb.PageCount, ok = optionalPositive(f.PageCount); !ok {
		fail("page_count", "Pages must be a whole number above zero, or left blank.")
		return
	}
	b, err := s.books.Add(r.Context(), nb)
	var (
		verr   *books.ValidationError
		exists *books.ExistsError
	)
	switch {
	case errors.As(err, &verr):
		fail(verr.Field, fieldSentence(verr.Field, verr.Message))
	case errors.As(err, &exists):
		http.Redirect(w, r, bookURL(exists.ID)+"?notice=exists", http.StatusSeeOther)
	case err != nil:
		s.serverError(w, r, err)
	default:
		http.Redirect(w, r, bookURL(b.ID)+"?notice=added", http.StatusSeeOther)
	}
}

// optionalPositive parses a blank (0) or a whole number above zero.
func optionalPositive(s string) (int, bool) {
	if s == "" {
		return 0, true
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n > 0
}

// searchPage serves GET /search?q=: books stored here, and with
// source=openlibrary, Open Library's results too. Picking an Open
// Library result looks it up by ISBN, which stores it.
func (s *Web) searchPage(w http.ResponseWriter, r *http.Request) {
	data := searchData{
		Q:           strings.TrimSpace(r.URL.Query().Get("q")),
		OpenLibrary: r.URL.Query().Get("source") == "openlibrary",
	}
	if data.Q == "" {
		data.OpenLibrary = false
		s.render(w, r, http.StatusOK, "search", data)
		return
	}
	u, _ := auth.UserFrom(r.Context())
	var err error
	if data.Local, err = s.lib.Search(r.Context(), u.ID, data.Q, books.MaxSearchLimit); err != nil {
		s.serverError(w, r, err)
		return
	}
	data.More = len(data.Local) == books.MaxSearchLimit
	if data.OpenLibrary {
		data.Remote, err = s.books.SearchOpenLibrary(r.Context(), data.Q, books.DefaultSearchLimit)
		switch {
		case errors.Is(err, books.ErrUnavailable):
			s.log.Warn("open library search failed", "err", err)
			data.Unavailable = unavailable(err)
		case err != nil:
			s.serverError(w, r, err)
			return
		}
	}
	s.render(w, r, http.StatusOK, "search", data)
}

// lookupURL is the scan page's lookup for isbn: it stores the book and
// opens its page. It is used in search results, so that page shouldn't offer
// "Scan another".
func lookupURL(isbn string) string { return "/scan?isbn=" + url.QueryEscape(isbn) + "&from=search" }

// newBookURL is the add-book form, prefilled with isbn if any.
func newBookURL(isbn string) string {
	if isbn == "" {
		return "/books/new"
	}
	return "/books/new?isbn=" + url.QueryEscape(isbn)
}
