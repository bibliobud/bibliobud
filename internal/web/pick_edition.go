// Choosing an edition of a book on Open Library, from a search result.

package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/bibliobud/bibliobud/internal/books"
)

type pickEditionData struct {
	Title       string
	Authors     []string
	Q           string // the search to go back to, or ""
	Rows        []editionRow
	More        string // address of the next page, or ""
	Unavailable string // as in scanData
}

// editionRow is one edition to choose.
type editionRow struct {
	books.Result
	Name       string // "Ace 1965"
	OtherTitle string // its title, if it isn't the page's
	Facts      string // "Paperback · 368 pages", or ""
	ByHand     string // address of the filled-in form for one without an ISBN
}

// searchResult is a book that Open Library found.
type searchResult struct {
	books.Result
	URL  string
	Pick bool // it has several editions, and URL lists them
}

// newSearchResult decides where a result leads: to the list of its editions,
// or straight to the book if there is only one or q is its ISBN.
func newSearchResult(res books.Result, q string) searchResult {
	isbn, err := books.NormalizeISBN(q)
	if res.Work == "" || res.Editions < 2 || err == nil && isbn == res.ISBN13 {
		return searchResult{Result: res, URL: lookupURL(res.ISBN13, res.Authors)}
	}
	return searchResult{Result: res, URL: pickEditionURL(res, q), Pick: true}
}

// pickEditionURL is the page that lists the editions of a search result. The
// address carries the title and authors, because Open Library's list of
// editions has no author names.
func pickEditionURL(res books.Result, q string) string {
	v := url.Values{"title": {res.Title}, "author": res.Authors, "q": {q}}
	return "/search/editions/" + url.PathEscape(res.Work) + "?" + v.Encode()
}

// pickEditionPage serves GET /search/editions/{work}: every edition Open
// Library has of a work. Choosing one looks up its ISBN, like a search
// result. One without an ISBN opens the add-book form, filled in.
func (s *Web) pickEditionPage(w http.ResponseWriter, r *http.Request) {
	work, query := r.PathValue("work"), r.URL.Query()
	offset, err := strconv.Atoi(query.Get("offset"))
	if err != nil || offset < 0 {
		offset = 0
	}
	data := pickEditionData{Title: strings.TrimSpace(query.Get("title")), Authors: query["author"], Q: query.Get("q")}
	found, more, err := s.books.OpenLibraryEditions(r.Context(), work, offset)
	switch {
	case errors.Is(err, books.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.Is(err, books.ErrUnavailable):
		s.log.Warn("open library editions failed", "err", err)
		data.Unavailable = unavailable(err)
		s.render(w, r, http.StatusBadGateway, "pick_edition", data)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	if data.Title == "" && len(found) > 0 {
		data.Title = found[0].Title
	}
	for _, res := range found {
		data.Rows = append(data.Rows, newEditionRow(res, data.Title, data.Authors))
	}
	if more {
		query.Set("offset", strconv.Itoa(offset+len(found)))
		data.More = r.URL.Path + "?" + query.Encode()
	}
	s.render(w, r, http.StatusOK, "pick_edition", data)
}

// newEditionRow describes one edition. title and authors are the book's.
func newEditionRow(res books.Result, title string, authors []string) editionRow {
	row := editionRow{
		Result: res,
		Name:   upperFirst(editionName(books.Book{ISBN13: res.ISBN13, Publisher: res.Publisher, PublishedYear: res.PublishedYear})),
	}
	if !strings.EqualFold(res.Title, title) {
		row.OtherTitle = res.Title
	}
	var facts []string
	if res.Format != "" && !strings.EqualFold(res.Format, "unknown binding") {
		facts = append(facts, upperFirst(res.Format))
	}
	if res.PageCount != 0 {
		facts = append(facts, strconv.Itoa(res.PageCount)+" pages")
	}
	row.Facts = strings.Join(facts, " · ")
	if res.ISBN13 == "" {
		nb := books.NewBook{
			Title: res.Title, Authors: authors, Publisher: res.Publisher, PublishedYear: res.PublishedYear,
			PageCount: res.PageCount, CoverURL: res.CoverURL, OpenLibraryWork: res.Work,
		}
		if nb.Title == "" {
			nb.Title = title
		}
		row.ByHand = completeBookURL(nb, "")
	}
	return row
}
