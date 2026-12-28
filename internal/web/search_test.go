package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/books/bookstest"
)

// searchEnv is a testEnv that counts the requests to Open Library.
type searchEnv struct{ *testEnv }

// page opens path, which must send n requests.
func (e searchEnv) page(t *testing.T, n int64, path string) string {
	t.Helper()
	before := e.ol.Requests.Load()
	body := wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	if got := e.ol.Requests.Load() - before; got != n {
		t.Errorf("%s sent %d requests, want %d", path, got, n)
	}
	return body
}

// wantRows checks the titles in a list of books, in their order.
func wantRows(t *testing.T, body string, titles ...string) {
	t.Helper()
	var got []string
	for _, part := range strings.Split(body, `<span class="book-title">`)[1:] {
		title, _, _ := strings.Cut(part, "</span>")
		got = append(got, title)
	}
	if strings.Join(got, "|") != strings.Join(titles, "|") {
		t.Errorf("rows = %q, want %q", got, titles)
	}
}

const askButton = `<input type="hidden" name="source" value="openlibrary">`

func TestSearchPage(t *testing.T) {
	e := searchEnv{newTestEnv(t)}
	dune, err := e.web.books.Add(t.Context(), books.NewBook{Title: "Dune", Authors: []string{"Frank Herbert"}, OpenLibraryWork: "OL1W", Source: books.SourceManual})
	if err != nil {
		t.Fatal(err)
	}
	body := e.page(t, 0, "/search")
	wantContains(t, body, `role="search"`)
	wantNotContains(t, body, "Find more books", "scan a barcode")

	// Something matches, so only the button asks Open Library.
	body = e.page(t, 0, "/search?q=herbert")
	wantRows(t, body, "Dune")
	wantContains(t, body, `href="`+bookURL(dune.ID)+`"`, "Frank Herbert", askButton, "Not here?", "Find more books", "This can take 10 seconds")

	e.ol.SetSearch(
		bookstest.SearchDoc{Title: "Dune Messiah", Authors: []string{"Frank Herbert"}, ISBNs: []string{"9780441172696"}, Work: "OL2W", Editions: 1},
		bookstest.SearchDoc{Title: "Dune", Authors: []string{"Frank Herbert"}, ISBNs: []string{"9780306406157"}, Work: "OL1W", Editions: 90},
		bookstest.SearchDoc{Title: "Children of Dune", Authors: []string{"Frank Herbert"}, ISBNs: []string{"9781861972712"}, Work: "OL3W", Editions: 40})
	body = e.page(t, 1, "/search?q=herbert&source=openlibrary")
	wantRows(t, body, "Dune", "Dune Messiah", "Children of Dune")
	wantContains(t, body, `href="/scan?author=Frank&#43;Herbert&amp;from=search&amp;isbn=9780441172696"`, "/search/editions/OL3W?", "40 editions")
	wantNotContains(t, body, askButton, "90 editions", "Open Library", "On this server")
	e.page(t, 0, "/search?q=Herbert&source=openlibrary")

	// Other words find the same books, without asking.
	body = e.page(t, 0, "/search?q=dune+frank")
	wantRows(t, body, "Dune", "Children of Dune", "Dune Messiah")
	wantContains(t, body, askButton)
	wantNotContains(t, href(t, body, "/search/editions/OL3W"), "source=")

	e.ol.FailWith(http.StatusServiceUnavailable)
	body = e.page(t, 1, "/search?q=dune&source=openlibrary")
	wantRows(t, body, "Dune", "Children of Dune", "Dune Messiah")
	wantContains(t, body, "Open Library is busy right now", askButton)
	e.ol.FailWith(http.StatusInternalServerError)
	wantContains(t, e.page(t, 1, "/search?q=dune&source=openlibrary"), "Open Library can&#39;t be reached")
}

// A search that matches nothing here asks by itself, but not after a failure.
func TestSearchAsksByItself(t *testing.T) {
	e := searchEnv{newTestEnv(t)}
	e.ol.SetSearch()
	body := e.page(t, 1, "/search?q=nothing")
	wantContains(t, body, "No books match “nothing”.")
	wantNotContains(t, body, askButton)
	e.page(t, 0, "/search?q=nothing")

	e.ol.SetSearch(bookstest.SearchDoc{Title: "Weyward", ISBNs: []string{"9780306406157"}, Work: "OL1W", Editions: 2})
	wantRows(t, e.page(t, 1, "/search?q=emilia"), "Weyward")

	e.ol.FailWith(http.StatusServiceUnavailable)
	wantContains(t, e.page(t, 1, "/search?q=first"), "Open Library is busy right now", askButton)
	body = e.page(t, 0, "/search?q=second")
	wantContains(t, body, "No books here match “second”. Open Library had a problem a moment ago, so it wasn't asked.", askButton)
	wantNotContains(t, body, "Open Library is busy")
	e.ol.FailWith(0)
	wantRows(t, e.page(t, 1, "/search?q=second&source=openlibrary"), "Weyward")
}

// An ISBN that isn't here is looked up, which is one request instead of two.
func TestSearchISBN(t *testing.T) {
	e := searchEnv{newTestEnv(t)}
	e.ol.AddEdition("9780306406157", bookstest.Edition{Title: "Weyward", Authors: []string{"Emilia Hart"}})
	to := lookupURL("0-306-40615-2", nil)
	wantRedirect(t, get(t, e.mux, "/search?q=0-306-40615-2", e.cookie()), to)
	get(t, e.mux, to, e.cookie())
	body := e.page(t, 0, "/search?q=0-306-40615-2&source=openlibrary")
	wantRows(t, body, "Weyward")
	wantNotContains(t, body, askButton)
}

// The title of any edition finds the book. If it is stored, its row leads to
// its page, although its own title doesn't match.
func TestSearchTranslatedTitle(t *testing.T) {
	e := searchEnv{newTestEnv(t)}
	e.ol.SetSearch(bookstest.SearchDoc{Title: "The Hobbit", Authors: []string{"J.R.R. Tolkien"}, ISBNs: []string{"9780306406157"}, Work: "OL1W", Editions: 2})
	e.ol.SetWorkEditions("OL1W",
		bookstest.WorkEdition{Title: "The Hobbit", Authors: []string{"J.R.R. Tolkien"}, ISBN: "9780306406157"},
		bookstest.WorkEdition{Title: "Der kleine Hobbit", ISBN: "9781861972712"})
	e.page(t, 1, "/search?q=hobbit")
	e.page(t, 1, "/search/editions/OL1W")
	wantRows(t, e.page(t, 0, "/search?q=kleine"), "Der kleine Hobbit")
	wantRows(t, e.page(t, 0, "/search?q=tolkien"), "The Hobbit")

	b, _, err := e.web.books.Lookup(t.Context(), "9780306406157")
	if err != nil {
		t.Fatal(err)
	}
	body := e.page(t, 0, "/search?q=kleine")
	wantRows(t, body, "The Hobbit")
	wantContains(t, body, `href="`+bookURL(b.ID)+`"`)

	// The book's page leads to the other editions.
	body = e.page(t, 0, bookURL(b.ID))
	wantContains(t, body, "See other editions")
	body = e.page(t, 0, href(t, body, "/search/editions/OL1W"))
	wantContains(t, body, "<cite>The Hobbit</cite> by J.R.R. Tolkien", "Der kleine Hobbit")
	wantNotContains(t, body, "Back to the search results")
}

// With a full page of stored books, nothing that Open Library finds would show.
func TestSearchFull(t *testing.T) {
	e := searchEnv{newTestEnv(t)}
	for range books.MaxSearchLimit {
		if _, err := e.web.books.Add(t.Context(), books.NewBook{Title: "Dune", Source: books.SourceManual}); err != nil {
			t.Fatal(err)
		}
	}
	body := e.page(t, 0, "/search?q=dune&source=openlibrary")
	wantContains(t, body, "Showing the first 50 matches")
	wantNotContains(t, body, askButton)
}
