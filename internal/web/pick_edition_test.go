package web

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/books/bookstest"
)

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
