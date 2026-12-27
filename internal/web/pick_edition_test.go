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

// href returns the address of the first link whose address contains part.
func href(t *testing.T, body, part string) string {
	t.Helper()
	for _, m := range regexp.MustCompile(`href="([^"]*)"`).FindAllStringSubmatch(body, -1) {
		if h := html.UnescapeString(m[1]); strings.Contains(h, part) {
			return h
		}
	}
	t.Fatalf("no link to %q in:\n%s", part, body)
	return ""
}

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

// From a search result to the wanted edition's book page, link by link.
func TestPickEdition(t *testing.T) {
	e := newTestEnv(t)
	page := func(path string) string {
		t.Helper()
		return wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	}
	e.ol.SetSearch(
		bookstest.SearchDoc{Title: "Weyward", Authors: []string{"Emilia Hart"}, ISBNs: []string{"9780306406157"}, Work: "OL1W", Editions: 60},
		bookstest.SearchDoc{Title: "Only One", ISBNs: []string{"9780140328721"}, Work: "OL2W", Editions: 1},
	)
	editions := []bookstest.WorkEdition{
		{Title: "weyward", ISBN: "9781861972712", Publisher: "HarperCollins", PublishDate: "2023", Pages: 368, Format: "paperback", CoverID: 7},
		{Title: "Die Frauen", Publisher: "Lübbe", Format: "Unknown Binding"},
	}
	for len(editions) < 60 {
		editions = append(editions, bookstest.WorkEdition{Title: "Weyward", Publisher: "Later"})
	}
	e.ol.SetWorkEditions("OL1W", editions...)
	e.ol.AddEdition("9781861972712", bookstest.Edition{Title: "Weyward", Authors: []string{"Emilia Hart"}, Work: "OL1W"})

	body := page("/search?q=weyward&source=openlibrary")
	wantContains(t, body, "60 editions", "No author listed", "isbn=9780140328721")
	wantNotContains(t, body, "1 editions", "/search/editions/OL2W", "isbn=9780306406157")

	// Someone who searched for an ISBN has already chosen.
	byISBN := page("/search?q=0-306-40615-2&source=openlibrary")
	wantContains(t, byISBN, "isbn=9780306406157")
	wantNotContains(t, byISBN, "/search/editions/OL1W")

	body = page(href(t, body, "/search/editions/OL1W"))
	wantContains(t, body, "<cite>Weyward</cite> by Emilia Hart", "Choose this edition", "HarperCollins 2023", "Paperback · 368 pages", "ISBN 9781861972712",
		"Die Frauen", "No ISBN listed", "Add by hand", "/search?q=weyward&amp;source=openlibrary")
	wantNotContains(t, body, ">weyward<", "Unknown Binding", "Emilia Hart</span>")
	if n := strings.Count(body, `class="book-item"`); n != books.EditionsPageSize {
		t.Errorf("%d editions on the first page", n)
	}

	more := page(href(t, body, "offset=50"))
	wantContains(t, more, "<cite>Weyward</cite> by Emilia Hart", "Later")
	wantNotContains(t, more, "More editions")
	if n := strings.Count(more, `class="book-item"`); n != 10 {
		t.Errorf("%d editions on the second page", n)
	}

	rec := get(t, e.mux, href(t, body, "isbn=9781861972712"), e.cookie())
	b, err := e.web.books.ByISBN(t.Context(), "9781861972712")
	if err != nil {
		t.Fatal(err)
	}
	wantRedirect(t, rec, bookURL(b.ID))

	// One without an ISBN opens the form, filled in.
	body = page(href(t, body, "/books/new?"))
	wantContains(t, body, `value="Die Frauen"`, "Emilia Hart</textarea>", `value="Lübbe"`, `name="openlibrary_work" value="OL1W"`)
}

func TestPickEditionErrors(t *testing.T) {
	e := newTestEnv(t)
	for _, work := range []string{"OL9W", "x"} {
		wantHTML(t, get(t, e.mux, "/search/editions/"+work, e.cookie()), http.StatusNotFound)
	}
	e.ol.SetWorkEditions("OL1W", bookstest.WorkEdition{Title: "Weyward"})
	for _, offset := range []string{"-1", "x", "99999999999999999999"} {
		wantContains(t, wantHTML(t, get(t, e.mux, "/search/editions/OL1W?offset="+offset, e.cookie()), http.StatusOK), "<cite>Weyward</cite>", "No ISBN listed")
	}
	wantContains(t, wantHTML(t, get(t, e.mux, "/search/editions/OL1W?offset=5", e.cookie()), http.StatusOK), "lists no more editions")
	e.ol.FailWith(http.StatusServiceUnavailable)
	body := wantHTML(t, get(t, e.mux, "/search/editions/OL1W?title=Weyward&q=wey", e.cookie()), http.StatusBadGateway)
	wantContains(t, body, "Open Library is busy right now", "Back to the search results", `href="/books/new"`)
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
