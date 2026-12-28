package web

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
)

type searchData struct {
	Q           string
	Rows        []searchRow // one per book, whatever its editions
	Cut         bool        // cut off at books.MaxSearchLimit
	FindMore    bool        // offer to ask Open Library
	Paused      bool        // Open Library should have been asked, but had a problem just before
	Unavailable string      // as in scanData
}

// searchRow is one book, whether it is stored or only in the local copy of
// Open Library. The page doesn't say which.
type searchRow struct {
	URL           string
	Title         string
	Authors       []string
	CoverURL      string
	Publisher     string // of the edition shown, and "" if there are more to choose from
	PublishedYear int
	Editions      int
}

func storedRow(f library.Found) searchRow {
	return searchRow{URL: bookURL(f.Book.ID), Title: f.Book.Title, Authors: f.Book.Authors, CoverURL: f.Book.CoverURL,
		Publisher: f.Book.Publisher, PublishedYear: f.Book.PublishedYear, Editions: f.Editions}
}

// openLibraryRow leads to the list of the book's editions, or straight to
// the book if there is only one. q and asked are for the way back.
func openLibraryRow(res books.Result, q string, asked bool) searchRow {
	row := searchRow{Title: res.Title, Authors: res.Authors, CoverURL: res.CoverURL, Editions: res.Editions}
	if res.Work != "" && (res.Editions > 1 || res.ISBN13 == "") {
		row.URL = pickEditionURL(res.Work, res.Title, res.Authors, q, asked)
		return row
	}
	row.URL, row.Publisher, row.PublishedYear = lookupURL(res.ISBN13, res.Authors), res.Publisher, res.PublishedYear
	return row
}

// searchURL is the search page for q. If asked is true, it asks Open Library
// too.
func searchURL(q string, asked bool) string {
	v := url.Values{"q": {q}}
	if asked {
		v.Set("source", "openlibrary")
	}
	return "/search?" + v.Encode()
}

// pickEditionURL is the page that lists the editions of a work. The address
// carries the title and authors, because Open Library's list of editions has
// no author names. q, if any, is the search to go back to.
func pickEditionURL(work, title string, authors []string, q string, asked bool) string {
	v := url.Values{"title": {title}, "author": authors}
	if q != "" {
		v.Set("q", q)
	}
	if asked {
		v.Set("source", "openlibrary")
	}
	return "/search/editions/" + url.PathEscape(work) + "?" + v.Encode()
}

// searchPage serves GET /search?q=: stored books, then others from the local
// copy of Open Library. It asks Open Library too if nothing matches, or with
// source=openlibrary. An ISBN that isn't stored goes to the lookup instead.
func (s *Web) searchPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	data := searchData{Q: strings.TrimSpace(r.URL.Query().Get("q"))}
	if data.Q == "" {
		s.render(w, r, http.StatusOK, "search", data)
		return
	}
	u, _ := auth.UserFrom(ctx)
	stored, err := s.lib.Search(ctx, u.ID, data.Q, books.MaxSearchLimit)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if _, err := books.NormalizeISBN(data.Q); err == nil {
		if len(stored) == 0 {
			http.Redirect(w, r, lookupURL(data.Q, nil), http.StatusSeeOther)
			return
		}
		data.Rows = []searchRow{storedRow(stored[0])}
		s.render(w, r, http.StatusOK, "search", data)
		return
	}
	others, err := s.books.SearchKept(ctx, data.Q, books.MaxSearchLimit)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	search := s.books.SearchOpenLibrary
	full := len(stored) == books.MaxSearchLimit // no room for what it finds
	asked := r.URL.Query().Get("source") == "openlibrary" && !full
	if !asked && len(stored)+len(others) == 0 {
		asked, search = true, s.books.AutoSearch
	}
	if asked {
		found, err := search(ctx, data.Q, books.DefaultSearchLimit)
		switch {
		case err == nil:
			others = append(found[:len(found):len(found)], others...) // found is shared
		case errors.Is(err, books.ErrPaused):
			asked, data.Paused = false, true
		case errors.Is(err, books.ErrUnavailable):
			s.log.Warn("open library search failed", "err", err)
			asked = false
			data.Unavailable = unavailable(err)
		default:
			s.serverError(w, r, err)
			return
		}
	}
	data.FindMore = !asked && !full
	if data.Rows, err = s.searchRows(r, u.ID, stored, others, data.Q, asked); err != nil {
		s.serverError(w, r, err)
		return
	}
	if len(data.Rows) >= books.MaxSearchLimit {
		data.Rows, data.Cut = data.Rows[:books.MaxSearchLimit], true
	}
	s.render(w, r, http.StatusOK, "search", data)
}

// searchRows makes one row for each book: the stored ones, then the others
// in their order. One of others can be a stored book that didn't match by its
// own title.
func (s *Web) searchRows(r *http.Request, userID int64, stored []library.Found, others []books.Result, q string, asked bool) ([]searchRow, error) {
	seenWork, seenOther := map[int64]bool{}, map[string]bool{}
	for _, f := range stored {
		seenWork[f.Book.WorkID] = true
	}
	matches, err := s.books.Stored(r.Context(), others)
	if err != nil {
		return nil, err
	}
	var (
		alsoStored []books.Book
		rest       []searchRow
	)
	for i, res := range others {
		key := res.Work
		if key == "" {
			key = res.ISBN13
		}
		switch b := matches[i]; {
		case b.ID != 0 && !seenWork[b.WorkID]:
			seenWork[b.WorkID] = true
			alsoStored = append(alsoStored, b)
		case b.ID == 0 && !seenOther[key]:
			rest = append(rest, openLibraryRow(res, q, asked))
		}
		seenOther[key] = true
	}
	more, err := s.lib.Found(r.Context(), userID, alsoStored)
	if err != nil {
		return nil, err
	}
	var rows []searchRow
	for _, f := range append(stored, more...) {
		rows = append(rows, storedRow(f))
	}
	return append(rows, rest...), nil
}
