package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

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

// bookForm is the add-book form's values, as typed. Authors has one name per
// line. The last five are hidden fields.
type bookForm struct {
	ISBN, Title, Authors, Publisher, PublishedYear, PageCount string

	CoverURL, OpenLibraryWork string
	// CoverISBN is the ISBN that CoverURL and OpenLibraryWork belong to.
	CoverISBN string
	// Source is "openlibrary" if the values started out as Open Library's.
	Source string
	// From is "scan" if they came from a scan, for "Scan another".
	From string
}

type newBookData struct {
	Form   bookForm
	Errors fieldErrors
	Answer *answer // "do I have this?", or nil if the form started out empty
}

type searchData struct {
	Q           string
	Local       []library.Found // one per book, whatever its editions
	More        bool            // Local was cut off at books.MaxSearchLimit
	OpenLibrary bool            // the Open Library search was asked for
	Remote      []searchResult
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
// redirects to its page, or to the add-book form if its author is missing.
func (s *Web) scanPage(w http.ResponseWriter, r *http.Request) {
	data := scanData{ISBN: strings.TrimSpace(r.URL.Query().Get("isbn"))}
	if data.ISBN == "" {
		s.render(w, r, http.StatusOK, "scan", data)
		return
	}
	b, err := s.books.LookupWithAuthor(r.Context(), data.ISBN)
	var noAuthor *books.NoAuthorError
	switch {
	case errors.As(err, &noAuthor):
		// The search result may have named the authors.
		noAuthor.Book.Authors = r.URL.Query()["author"]
		from := "scan"
		if r.URL.Query().Get("from") == "search" {
			from = ""
		}
		http.Redirect(w, r, completeBookURL(noAuthor.Book, from), http.StatusSeeOther)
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

// newBookPage serves GET /books/new: the manual-entry form. The query can
// fill in any of its fields: the ISBN when a lookup finds nothing, and all
// that Open Library knows when it lacks an author or an ISBN.
func (s *Web) newBookPage(w http.ResponseWriter, r *http.Request) {
	f := readBookForm(r.URL.Query())
	f.CoverISBN = f.ISBN
	s.showNewBook(w, r, http.StatusOK, f, nil)
}

// readBookForm reads the add-book form's fields, from a query or a posted
// form. A cover from anywhere but Open Library is dropped, and books.Add
// ignores a work id that can't be right.
func readBookForm(v url.Values) bookForm {
	f := bookForm{
		ISBN:            strings.TrimSpace(v.Get("isbn")),
		Title:           strings.TrimSpace(v.Get("title")),
		Authors:         v.Get("authors"),
		Publisher:       strings.TrimSpace(v.Get("publisher")),
		PublishedYear:   strings.TrimSpace(v.Get("published_year")),
		PageCount:       strings.TrimSpace(v.Get("page_count")),
		OpenLibraryWork: v.Get("openlibrary_work"),
		CoverISBN:       v.Get("cover_isbn"),
		Source:          v.Get("source"),
		From:            v.Get("from"),
	}
	if c := v.Get("cover_url"); books.IsCover(c) {
		f.CoverURL = c
	}
	return f
}

// showNewBook renders the add-book form. For a book from Open Library it
// answers "do I have this?" first, as the book page would: someone who
// scans a book in a shop needs that, not a form. A title too long to store is
// too long to search for as well.
func (s *Web) showNewBook(w http.ResponseWriter, r *http.Request, status int, f bookForm, errs fieldErrors) {
	data := newBookData{Form: f, Errors: errs}
	if f.Source == "openlibrary" && utf8.RuneCountInString(f.Title) <= books.MaxTitleLen {
		u, _ := auth.UserFrom(r.Context())
		b := books.Book{Title: f.Title, Authors: splitAuthors(f.Authors), OpenLibraryWork: f.OpenLibraryWork}
		matches, err := s.lib.MatchesFor(r.Context(), u.ID, b)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		a := newAnswer(b, false, library.Detail{}, nil, matches)
		data.Answer = &a
	}
	s.render(w, r, status, "book_new", data)
}

// splitAuthors reads the form's authors, one per line.
func splitAuthors(s string) []string {
	var out []string
	for _, a := range strings.Split(s, "\n") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// createBook serves POST /books: add a book by hand. An ISBN that is
// already stored goes to that book instead; books are never overwritten.
func (s *Web) createBook(w http.ResponseWriter, r *http.Request) {
	if err := parseForm(w, r); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "The form could not be read.")
		return
	}
	f := readBookForm(r.PostForm)
	fail := func(field, msg string) {
		s.showNewBook(w, r, http.StatusUnprocessableEntity, f, fieldErrors{field: msg})
	}
	nb := books.NewBook{
		ISBN: f.ISBN, Title: f.Title, Publisher: f.Publisher,
		Authors: splitAuthors(f.Authors), Source: books.SourceManual,
	}
	if sameISBN(f.ISBN, f.CoverISBN) { // otherwise it became another book
		nb.CoverURL, nb.OpenLibraryWork = f.CoverURL, f.OpenLibraryWork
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
		target := bookURL(b.ID) + "?notice=added"
		if f.From == "scan" {
			target += "&from=scan"
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	}
}

// sameISBN reports whether a and b are one ISBN, however each is written.
func sameISBN(a, b string) bool {
	a13, errA := books.NormalizeISBN(a)
	b13, errB := books.NormalizeISBN(b)
	return a == b || errA == nil && errB == nil && a13 == b13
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
// source=openlibrary, Open Library's results too (see newSearchResult).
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
		found, err := s.books.SearchOpenLibrary(r.Context(), data.Q, books.DefaultSearchLimit)
		switch {
		case errors.Is(err, books.ErrUnavailable):
			s.log.Warn("open library search failed", "err", err)
			data.Unavailable = unavailable(err)
		case err != nil:
			s.serverError(w, r, err)
			return
		}
		for _, res := range found {
			data.Remote = append(data.Remote, newSearchResult(res, data.Q))
		}
	}
	s.render(w, r, http.StatusOK, "search", data)
}

// lookupURL is the scan page's lookup for isbn: it stores the book and
// opens its page. It is used in search results, so that page shouldn't offer
// "Scan another". authors are for the add-book form, which opens if the
// lookup finds none.
func lookupURL(isbn string, authors []string) string {
	return "/scan?" + url.Values{"isbn": {isbn}, "author": authors, "from": {"search"}}.Encode()
}

// newBookURL is the add-book form, prefilled with isbn if any.
func newBookURL(isbn string) string {
	if isbn == "" {
		return "/books/new"
	}
	return "/books/new?isbn=" + url.QueryEscape(isbn)
}

// completeBookURL is the add-book form filled in with what Open Library
// knows about a book, for a person to complete. from is as in bookForm.
func completeBookURL(b books.NewBook, from string) string {
	v := url.Values{"source": {"openlibrary"}}
	number := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	for name, value := range map[string]string{
		"isbn": b.ISBN, "title": b.Title, "authors": strings.Join(b.Authors, "\n"), "publisher": b.Publisher,
		"published_year": number(b.PublishedYear), "page_count": number(b.PageCount),
		"cover_url": b.CoverURL, "openlibrary_work": b.OpenLibraryWork, "from": from,
	} {
		if value != "" {
			v.Set(name, value)
		}
	}
	return "/books/new?" + v.Encode()
}
