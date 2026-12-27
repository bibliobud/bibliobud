package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/books/bookstest"
)

func TestBookPagesNeedUser(t *testing.T) {
	e := newTestEnv(t)
	for _, path := range []string{"/scan", "/search?q=x", "/books/new", "/books/1"} {
		wantRedirect(t, get(t, e.mux, path, nil), "/login?next="+url.QueryEscape(path))
	}
	wantRedirect(t, post(t, e.mux, "/books", url.Values{"title": {"x"}}, nil), "/login?next=%2Fbooks%2Fnew&expired=1")
}

func TestScanPage(t *testing.T) {
	e := newTestEnv(t)
	e.ol.AddEdition("9780140328721", bookstest.Edition{Title: "Fantastic Mr. Fox", Authors: []string{"Roald Dahl"}})

	body := wantHTML(t, get(t, e.mux, "/scan", e.cookie()), http.StatusOK)
	wantContains(t, body, `<form class="stack" method="get" action="/scan" id="scan-form">`,
		`src="/static/scan.js?v=`, `id="scanner" hidden`, `<a href="/scan" aria-current="page">Scan</a>`)

	rec := get(t, e.mux, "/scan?isbn=0-14-032872-6", e.cookie())
	b, err := e.web.books.ByISBN(context.Background(), "9780140328721")
	if err != nil {
		t.Fatalf("lookup didn't store the book: %v", err)
	}
	wantRedirect(t, rec, bookURL(b.ID)+"?from=scan")
	wantRedirect(t, get(t, e.mux, lookupURL("9780140328721", nil), e.cookie()), bookURL(b.ID))

	body = wantHTML(t, get(t, e.mux, "/scan?isbn=12345", e.cookie()), http.StatusUnprocessableEntity)
	wantContains(t, body, "isn&#39;t a valid ISBN", `value="12345"`, `aria-invalid="true"`)

	body = wantHTML(t, get(t, e.mux, "/scan?isbn=9780306406157", e.cookie()), http.StatusNotFound)
	wantContains(t, body, "doesn't know ISBN", `href="/books/new?isbn=9780306406157"`)

	// A fresh ISBN: 9780306406157 is now in the negative cache.
	e.ol.FailWith(http.StatusServiceUnavailable)
	body = wantHTML(t, get(t, e.mux, "/scan?isbn=9780000000002", e.cookie()), http.StatusBadGateway)
	wantContains(t, body, "Open Library is busy right now. Try again in a minute, or", `href="/books/new?isbn=9780000000002"`)
	wantNotContains(t, body, "can&#39;t be reached")
	e.ol.FailWith(http.StatusInternalServerError)
	body = wantHTML(t, get(t, e.mux, "/scan?isbn=9780000000002", e.cookie()), http.StatusBadGateway)
	wantContains(t, body, "can&#39;t be reached", `href="/books/new?isbn=9780000000002"`)
}

func TestAddBookPages(t *testing.T) {
	e := newTestEnv(t)

	body := wantHTML(t, get(t, e.mux, "/books/new?isbn=9780306406157", e.cookie()), http.StatusOK)
	wantContains(t, body, `<form class="stack" method="post" action="/books">`, `value="9780306406157"`, `<textarea id="authors"`)

	rec := post(t, e.mux, "/books", url.Values{
		"title": {"Notes"}, "authors": {"A. Writer\r\n\r\nB <Writer>\r\n"}, "isbn": {"978-0-306-40615-7"},
		"publisher": {"Pub"}, "published_year": {"2001"}, "page_count": {""},
	}, e.cookie())
	b, err := e.web.books.ByISBN(context.Background(), "9780306406157")
	if err != nil {
		t.Fatal(err)
	}
	wantRedirect(t, rec, bookURL(b.ID)+"?notice=added")
	if len(b.Authors) != 2 || b.Authors[1] != "B <Writer>" || b.PageCount != 0 || b.Source != books.SourceManual {
		t.Errorf("stored %+v", b)
	}

	body = wantHTML(t, get(t, e.mux, bookURL(b.ID)+"?notice=added", e.cookie()), http.StatusOK)
	wantContains(t, body, "<title>Notes · BiblioBud</title>", "Book added.", "A. Writer, B &lt;Writer&gt;",
		"<dd>9780306406157</dd>", "<dd>2001</dd>", "Added by hand")

	// Same ISBN: goes to the stored book, which is unchanged.
	rec = post(t, e.mux, "/books", url.Values{"title": {"Other"}, "isbn": {"9780306406157"}}, e.cookie())
	wantRedirect(t, rec, bookURL(b.ID)+"?notice=exists")

	for _, tt := range []struct {
		form url.Values
		want string
	}{
		{url.Values{"title": {" "}}, "Title is required."},
		{url.Values{"title": {"T"}, "isbn": {"123"}}, "ISBN must be a valid ISBN-10 or ISBN-13."},
		{url.Values{"title": {"T"}, "published_year": {"19x8"}}, "Year must be a whole number"},
		{url.Values{"title": {"T"}, "page_count": {"0"}}, "Pages must be a whole number above zero"},
	} {
		body := wantHTML(t, post(t, e.mux, "/books", tt.form, e.cookie()), http.StatusUnprocessableEntity)
		wantContains(t, body, tt.want)
	}
}

func TestBookPageNotFound(t *testing.T) {
	e := newTestEnv(t)
	for _, path := range []string{"/books/999", "/books/0", "/books/01", "/books/x"} {
		wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusNotFound)
	}
}

func TestSearchPage(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	b, err := e.web.books.Add(ctx, books.NewBook{Title: "Dune", Authors: []string{"Frank Herbert"}, Source: books.SourceManual})
	if err != nil {
		t.Fatal(err)
	}

	body := wantHTML(t, get(t, e.mux, "/search", e.cookie()), http.StatusOK)
	wantContains(t, body, `role="search"`)
	wantNotContains(t, body, "On this server", "Search Open Library")

	body = wantHTML(t, get(t, e.mux, "/search?q=herbert", e.cookie()), http.StatusOK)
	wantContains(t, body, `href="/books/`+strconv.FormatInt(b.ID, 10)+`"`, ">Dune</span>", "Frank Herbert",
		`<input type="hidden" name="source" value="openlibrary">`, "Search Open Library", "This can take 10 seconds")
	n := e.ol.Requests.Load()
	if n != 0 {
		t.Errorf("local search asked Open Library %d times", n)
	}

	e.ol.SetSearch(bookstest.SearchDoc{Title: "Dune Messiah", Authors: []string{"Frank Herbert"}, ISBNs: []string{"9780441172696"}})
	body = wantHTML(t, get(t, e.mux, "/search?q=herbert&source=openlibrary", e.cookie()), http.StatusOK)
	wantContains(t, body, "On Open Library", "Dune Messiah", `href="/scan?author=Frank&#43;Herbert&amp;from=search&amp;isbn=9780441172696"`)
	wantNotContains(t, body, `name="source" value="openlibrary"`)

	e.ol.FailWith(http.StatusServiceUnavailable)
	body = wantHTML(t, get(t, e.mux, "/search?q=herbert&source=openlibrary", e.cookie()), http.StatusOK)
	wantContains(t, body, ">Dune</span>", "Open Library is busy right now")
	e.ol.FailWith(http.StatusInternalServerError)
	body = wantHTML(t, get(t, e.mux, "/search?q=herbert&source=openlibrary", e.cookie()), http.StatusOK)
	wantContains(t, body, ">Dune</span>", "Open Library can&#39;t be reached")

	body = wantHTML(t, get(t, e.mux, "/search?q=nothing", e.cookie()), http.StatusOK)
	wantContains(t, body, "No books here match “nothing”.")
}
