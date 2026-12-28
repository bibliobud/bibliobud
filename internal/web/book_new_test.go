package web

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/books/bookstest"
	"github.com/bibliobud/bibliobud/internal/library"
)

const weywardCover = "https://covers.openlibrary.org/b/id/7-M.jpg"

// inputs returns what a browser would post for the page's named inputs.
func inputs(body string) url.Values {
	v := url.Values{}
	for _, tag := range regexp.MustCompile(`<input [^>]*>`).FindAllString(body, -1) {
		name := regexp.MustCompile(` name="([^"]*)"`).FindStringSubmatch(tag)
		value := regexp.MustCompile(` value="([^"]*)"`).FindStringSubmatch(tag)
		if name != nil && value != nil {
			v.Set(name[1], html.UnescapeString(value[1]))
		}
	}
	return v
}

// A book without an author isn't stored until someone has seen the form,
// which keeps what Open Library knows, also after a mistake.
func TestCompleteBook(t *testing.T) {
	e := newTestEnv(t)
	lib := library.New(e.db)
	own, err := e.web.books.Add(t.Context(), books.NewBook{Title: "Weyward", Authors: []string{"Emilia Hart"}, Source: books.SourceManual})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.AddCopy(t.Context(), e.user.ID, own.ID, library.CopyInput{Format: "hardcover"}); err != nil {
		t.Fatal(err)
	}
	e.ol.AddEdition("9780306406157", bookstest.Edition{Title: "Weyward", Pages: 336, Work: "OL2W", CoverID: 7})

	rec := get(t, e.mux, "/scan?isbn=9780306406157", e.cookie())
	if _, err := e.web.books.ByISBN(t.Context(), "9780306406157"); err == nil {
		t.Error("the scan stored a book without an author")
	}
	body := wantHTML(t, get(t, e.mux, rec.Header().Get("Location"), e.cookie()), http.StatusOK)
	wantContains(t, body, "No author was found", "You may own another edition", "It looks like <cite>Weyward</cite>: hardcover", weywardCover)

	form := inputs(body)
	form.Set("published_year", "soon")
	body = wantHTML(t, post(t, e.mux, "/books", form, e.cookie()), http.StatusUnprocessableEntity)
	wantContains(t, body, "Year must be a whole number", "You may own another edition")

	form = inputs(body)
	form.Set("published_year", "2023")
	form.Set("authors", "Emilia Hart")
	rec = post(t, e.mux, "/books", form, e.cookie())
	b, err := e.web.books.ByISBN(t.Context(), "9780306406157")
	if err != nil {
		t.Fatal(err)
	}
	wantRedirect(t, rec, bookURL(b.ID)+"?notice=added&from=scan")
	if b.CoverURL != weywardCover || b.OpenLibraryWork != "OL2W" || b.PageCount != 336 || len(b.Authors) != 1 || b.Source != books.SourceManual {
		t.Errorf("stored %+v", b)
	}
	body = wantHTML(t, get(t, e.mux, bookURL(b.ID), e.cookie()), http.StatusOK)
	wantContains(t, body, "You may own another edition", fmt.Sprintf(`name="same_as" value="%d"`, own.ID))
}

// The form opens with the author that the search result named.
func TestCompleteBookFromSearch(t *testing.T) {
	e := newTestEnv(t)
	e.ol.AddEdition("9780306406157", bookstest.Edition{Title: "Weyward"})
	rec := get(t, e.mux, lookupURL("9780306406157", []string{"Emilia Hart", "B. Writer"}), e.cookie())
	body := wantHTML(t, get(t, e.mux, rec.Header().Get("Location"), e.cookie()), http.StatusOK)
	wantContains(t, body, "Emilia Hart\nB. Writer</textarea>")
	wantNotContains(t, body, "No author was found", `name="from"`)
}

// The author stays optional, and only Open Library's covers and work ids
// are kept.
func TestCompleteBookWithoutAuthor(t *testing.T) {
	e := newTestEnv(t)
	q := url.Values{"source": {"openlibrary"}, "title": {"Beowulf"}, "cover_url": {"https://example.com/x.jpg"}, "openlibrary_work": {"nonsense"}}
	body := wantHTML(t, get(t, e.mux, "/books/new?"+q.Encode(), e.cookie()), http.StatusOK)
	wantContains(t, body, "Not in your library")
	wantNotContains(t, body, "example.com")

	rec := post(t, e.mux, "/books", q, e.cookie())
	wantNotContains(t, rec.Header().Get("Location"), "from=scan")
	path, _, _ := strings.Cut(rec.Header().Get("Location"), "?")
	body = wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	wantContains(t, body, "Beowulf", "No author listed")
	wantNotContains(t, body, "example.com")
	found, err := e.web.books.Search(t.Context(), "beowulf", 1)
	if err != nil || len(found) != 1 || found[0].CoverURL != "" || found[0].OpenLibraryWork != "" {
		t.Errorf("stored %+v, %v", found, err)
	}
}

// The cover and the hidden work id belong to the ISBN that was looked up.
func TestCompleteBookWithAnotherISBN(t *testing.T) {
	for _, tt := range []struct {
		name, isbn string
		keep       bool
	}{
		{"another book", "9780441013593", false},
		{"no ISBN", "", false},
		{"the same as ISBN-10", "0-306-40615-2", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.ol.AddEdition("9780306406157", bookstest.Edition{Title: "Weyward", Work: "OL2W", CoverID: 7})
			rec := get(t, e.mux, "/scan?isbn=9780306406157", e.cookie())
			form := inputs(wantHTML(t, get(t, e.mux, rec.Header().Get("Location"), e.cookie()), http.StatusOK))
			form.Set("title", "Dune")
			form.Set("isbn", tt.isbn)
			// The rule also holds after the form comes back with a mistake.
			form.Set("published_year", "soon")
			form = inputs(wantHTML(t, post(t, e.mux, "/books", form, e.cookie()), http.StatusUnprocessableEntity))
			form.Set("published_year", "")
			post(t, e.mux, "/books", form, e.cookie())

			found, err := e.web.books.Search(t.Context(), "dune", 1)
			if err != nil || len(found) != 1 {
				t.Fatalf("stored %+v, %v", found, err)
			}
			b := found[0]
			if kept := b.CoverURL == weywardCover && b.OpenLibraryWork == "OL2W"; kept != tt.keep {
				t.Errorf("kept the cover and work id = %v, want %v: %+v", kept, tt.keep, b)
			}
			if !tt.keep && (b.CoverURL != "" || b.OpenLibraryWork != "") {
				t.Errorf("kept one of the two: %+v", b)
			}
		})
	}
}

func TestCompleteBookWithLongTitle(t *testing.T) {
	e := newTestEnv(t)
	q := url.Values{"source": {"openlibrary"}, "title": {strings.Repeat("a", 55000)}}
	wantHTML(t, get(t, e.mux, "/books/new?"+q.Encode(), e.cookie()), http.StatusOK)
	body := wantHTML(t, post(t, e.mux, "/books", q, e.cookie()), http.StatusUnprocessableEntity)
	wantContains(t, body, "Title must be at most 500 characters")
}
