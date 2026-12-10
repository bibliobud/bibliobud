package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/library"
)

func sampleLibrary() libraryData {
	return libraryData{
		Tabs: []statusTab{{Label: "All", Href: "/library", Current: true}},
		Items: []library.Entry{{
			Book:   library.Book{ID: 1, Title: "Dune", Authors: []string{"Frank Herbert"}, CoverURL: "https://covers.example/1.jpg"},
			Status: library.StatusRead, Rating: 4, CopyCount: 1,
		}},
		Filter:  libraryFilter{Status: "read", Shelf: 2, Tag: 3},
		Shelves: []collectionItem{{ID: 2, Name: "SF"}},
		Tags:    []collectionItem{{ID: 3, Name: "fav"}},
		Older:   "/library?cursor=x",
	}
}

func sampleBook() bookData {
	errs := fieldErrors{"status": "bad", "rating": "bad", "started_on": "bad", "finished_on": "bad", "notes": "bad"}
	cv := newCopyView(7, copyForm{Format: "hardcover", Condition: "good", Signed: true, AcquiredOn: "2020-01-01", Notes: "n"})
	cv.Errors = fieldErrors{"format": "bad"}
	return bookData{
		Book:      library.Book{ID: 1, ISBN13: "9780441013593", Title: "Dune", Authors: []string{"Frank Herbert"}, Publisher: "Ace", PublishedYear: 1965, PageCount: 600},
		InLibrary: true,
		Entry: library.Detail{
			Entry:  library.Entry{Status: library.StatusReading, Rating: 3, CopyCount: 1},
			Copies: []library.Copy{{ID: 7, BookID: 1}},
		},
		Statuses: library.Statuses, Ratings: []int{1, 2, 3, 4, 5},
		EntryForm: entryForm{Rating: "3"}, EntryErrors: errs,
		CopyViews: []copyView{cv}, NewCopy: newCopyView(0, copyForm{}),
		ShelfToggles: []collectionToggle{{ID: 2, Name: "SF", On: true}, {ID: 3, Name: "Later"}},
		NewShelf:     "x", ShelfError: "bad", NewTag: "y", TagError: "bad",
	}
}

// insertBook adds a shared book with plain SQL and returns its id.
func (e *testEnv) insertBook(t *testing.T, title string) int64 {
	t.Helper()
	var id int64
	err := e.db.QueryRowContext(t.Context(),
		`INSERT INTO books (title, authors, publisher, source, created_at)
		 VALUES ($1, '["Frank Herbert"]', 'Chilton', 'manual', $2) RETURNING id`,
		title, time.Now().UTC()).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *testEnv) hx() map[string]string {
	h := e.cookie()
	h["HX-Request"] = "true"
	return h
}

func TestHomeRedirectsToLibrary(t *testing.T) {
	e := newTestEnv(t)
	wantRedirect(t, get(t, e.mux, "/", e.cookie()), "/library")
}

func TestLibraryPage(t *testing.T) {
	e := newTestEnv(t)
	body := wantHTML(t, get(t, e.mux, "/library", e.cookie()), http.StatusOK)
	wantContains(t, body, "No books here yet.", `<a href="/library" aria-current="page">All</a>`)

	lib := library.New(e.db)
	dune := e.insertBook(t, "Dune")
	emma := e.insertBook(t, "Emma")
	read := library.StatusRead
	if _, _, err := lib.Update(t.Context(), e.user.ID, dune, library.Patch{Status: &read, Rating: new(4)}); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.AddCopy(t.Context(), e.user.ID, emma, library.CopyInput{}); err != nil {
		t.Fatal(err)
	}
	// Another user's books don't show.
	other, _ := authtest.Login(t, e.db)
	if _, _, err := lib.Add(t.Context(), other.ID, e.insertBook(t, "Hidden")); err != nil {
		t.Fatal(err)
	}

	body = wantHTML(t, get(t, e.mux, "/library", e.cookie()), http.StatusOK)
	wantContains(t, body,
		fmt.Sprintf(`href="/books/%d"`, dune), fmt.Sprintf(`href="/books/%d"`, emma),
		"Frank Herbert", `<span class="badge status-read">Read</span>`, "★★★★☆", `<span class="badge owned">Owned</span>`)
	wantNotContains(t, body, "Hidden", "Older books")
	if strings.Index(body, "Emma") > strings.Index(body, "Dune") {
		t.Error("newest book should come first")
	}

	body = wantHTML(t, get(t, e.mux, "/library?status=read", e.cookie()), http.StatusOK)
	wantContains(t, body, "Dune", `<a href="/library?status=read" aria-current="page">Read</a>`)
	wantNotContains(t, body, "Emma")
	body = wantHTML(t, get(t, e.mux, "/library?status=none", e.cookie()), http.StatusOK)
	wantContains(t, body, "Emma")
	wantNotContains(t, body, "Dune")

	wantHTML(t, get(t, e.mux, "/library?status=owned", e.cookie()), http.StatusBadRequest)
	wantHTML(t, get(t, e.mux, "/library?cursor=nope", e.cookie()), http.StatusBadRequest)
}

func TestLibraryPaging(t *testing.T) {
	e := newTestEnv(t)
	lib := library.New(e.db)
	for i := range library.DefaultLimit + 1 {
		if _, _, err := lib.Add(t.Context(), e.user.ID, e.insertBook(t, fmt.Sprintf("Book %03d", i))); err != nil {
			t.Fatal(err)
		}
	}
	body := wantHTML(t, get(t, e.mux, "/library", e.cookie()), http.StatusOK)
	i := strings.Index(body, `<p class="pager"><a href="`)
	if i < 0 {
		t.Fatal("no Older link on a full page")
	}
	href := body[i+len(`<p class="pager"><a href="`):]
	href = strings.ReplaceAll(href[:strings.Index(href, `"`)], "&amp;", "&")
	body = wantHTML(t, get(t, e.mux, href, e.cookie()), http.StatusOK)
	wantContains(t, body, "Book 000")
	wantNotContains(t, body, "Book 001", "Older books")
}

func TestBookPage(t *testing.T) {
	e := newTestEnv(t)
	id := e.insertBook(t, "Dune")
	path := fmt.Sprintf("/books/%d", id)

	// Not in the library: an Add button.
	body := wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	wantContains(t, body, "<title>Dune · BiblioBud</title>", "by Frank Herbert", "Chilton",
		fmt.Sprintf(`<form method="post" action="/books/%d/library">`, id))
	wantNotContains(t, body, `id="entry"`)

	wantRedirect(t, post(t, e.mux, path+"/library", nil, e.cookie()), path)
	body = wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	wantContains(t, body, `id="entry"`, `id="copies"`, "Remove from library")

	for _, p := range []string{"/books/9999", "/books/abc", "/books/0", "/books/01"} {
		wantHTML(t, get(t, e.mux, p, e.cookie()), http.StatusNotFound)
	}
	wantHTML(t, post(t, e.mux, "/books/9999/library", nil, e.cookie()), http.StatusNotFound)

	// Signed out: to the login page.
	wantRedirect(t, get(t, e.mux, path, nil), "/login?next=%2Fbooks%2F"+fmt.Sprint(id))
}

func TestUpdateEntry(t *testing.T) {
	e := newTestEnv(t)
	id := e.insertBook(t, "Dune")
	path := fmt.Sprintf("/books/%d", id)
	lib := library.New(e.db)

	// A plain form: redirect back. Only posted fields change, and the
	// entry is created if needed.
	wantRedirect(t, post(t, e.mux, path+"/entry", url.Values{"status": {"reading"}}, e.cookie()), path)
	wantRedirect(t, post(t, e.mux, path+"/entry", url.Values{
		"rating": {"5"}, "started_on": {"2024-01-02"}, "finished_on": {""}, "notes": {"line 1\r\nline 2"},
	}, e.cookie()), path)
	d, err := lib.Get(t.Context(), e.user.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != library.StatusReading || d.Rating != 5 || d.StartedOn != "2024-01-02" || d.Notes != "line 1\nline 2" {
		t.Fatalf("entry = %+v", d.Entry)
	}

	// HTMX: the entry section comes back to swap in.
	rec := post(t, e.mux, path+"/entry", url.Values{"status": {"read"}}, e.hx())
	body := wantHTML(t, rec, http.StatusOK)
	wantContains(t, body, `<section id="entry"`, `value="read" aria-pressed="true"`)
	wantNotContains(t, body, "<title>", `id="copies"`)

	// Errors: 422 with the message, as a section or a whole page.
	body = wantHTML(t, post(t, e.mux, path+"/entry", url.Values{"rating": {"9"}}, e.hx()), http.StatusUnprocessableEntity)
	wantContains(t, body, `<section id="entry"`, "Rating must be a whole number from 1 to 5.")
	body = wantHTML(t, post(t, e.mux, path+"/entry", url.Values{"started_on": {"2024-02-30"}, "notes": {"kept"}}, e.cookie()), http.StatusUnprocessableEntity)
	wantContains(t, body, "<!DOCTYPE html>", "Start date must be a date written YYYY-MM-DD.", ">kept</textarea>")
	if d, _ := lib.Get(t.Context(), e.user.ID, id); d.Rating != 5 || d.Notes != "line 1\nline 2" {
		t.Fatalf("a rejected form changed the entry: %+v", d.Entry)
	}

	// A rejected status-only form shows the stored values in the details
	// form, so saving it afterwards doesn't clear them.
	body = wantHTML(t, post(t, e.mux, path+"/entry", url.Values{"status": {"owned"}}, e.hx()), http.StatusUnprocessableEntity)
	wantContains(t, body, `<option value="5" selected>`, `value="2024-01-02"`, ">line 1\nline 2</textarea>")

	wantHTML(t, post(t, e.mux, "/books/9999/entry", url.Values{"status": {"read"}}, e.cookie()), http.StatusNotFound)

}

// TestAfterBookPostRemoved covers an HTMX edit whose book was removed
// from the library (in another tab) before the section is re-rendered:
// the page reloads instead of showing forms for a book not in the
// library.
func TestAfterBookPostRemoved(t *testing.T) {
	e := newTestEnv(t)
	id := e.insertBook(t, "Dune")
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/books/%d/copies", id), nil)
	req.Header.Set("HX-Request", "true")
	authtest.AddCookie(req, e.token)
	rec := httptest.NewRecorder()
	e.web.auth.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.web.afterBookPost(w, r, id, "copies")
	}), e.web.serverError).ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || rec.Header().Get("HX-Redirect") != fmt.Sprintf("/books/%d", id) {
		t.Fatalf("got %d, HX-Redirect %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}
}

func TestCopiesPages(t *testing.T) {
	e := newTestEnv(t)
	id := e.insertBook(t, "Dune")
	path := fmt.Sprintf("/books/%d", id)
	lib := library.New(e.db)

	// Adding a copy adds the book to the library.
	wantRedirect(t, post(t, e.mux, path+"/copies", url.Values{
		"format": {"paperback"}, "condition": {"very_good"}, "signed": {"1"}, "acquired_on": {"2020-05-01"}, "notes": {"gift"},
	}, e.cookie()), path)
	copies, err := lib.Copies(t.Context(), e.user.ID, id)
	if err != nil || len(copies) != 1 {
		t.Fatalf("copies = %v, %v", copies, err)
	}
	c := copies[0]
	if c.Format != "paperback" || c.Condition != "very_good" || !c.Signed || c.AcquiredOn != "2020-05-01" || c.Notes != "gift" {
		t.Fatalf("copy = %+v", c)
	}
	body := wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	wantContains(t, body, `<option value="paperback" selected>Paperback</option>`, `<option value="very_good" selected>Very good</option>`)

	// HTMX add with an error: the copies section with the message.
	body = wantHTML(t, post(t, e.mux, path+"/copies", url.Values{"format": {"scroll"}}, e.hx()), http.StatusUnprocessableEntity)
	wantContains(t, body, `<section id="copies"`, "Format is not one of the allowed values.")

	// Edit: the form posts every field; an unchecked box clears signed.
	copyPath := fmt.Sprintf("%s/copies/%d", path, c.ID)
	body = wantHTML(t, post(t, e.mux, copyPath, url.Values{"format": {"hardcover"}, "condition": {""}, "acquired_on": {""}, "notes": {""}}, e.hx()), http.StatusOK)
	wantContains(t, body, `<section id="copies"`, `<option value="hardcover" selected>Hardcover</option>`)
	if c, _ = lib.Copy(t.Context(), e.user.ID, c.ID); c.Signed || c.Format != "hardcover" || c.AcquiredOn != "" {
		t.Fatalf("edited copy = %+v", c)
	}

	// Another user, or the wrong book in the path: 404.
	_, otherToken := authtest.Login(t, e.db)
	otherCookie := cookieHeader(otherToken)
	wantHTML(t, post(t, e.mux, copyPath, url.Values{"notes": {"mine"}}, otherCookie), http.StatusNotFound)
	wantHTML(t, post(t, e.mux, copyPath+"/delete", nil, otherCookie), http.StatusNotFound)
	other := e.insertBook(t, "Emma")
	wantHTML(t, post(t, e.mux, fmt.Sprintf("/books/%d/copies/%d", other, c.ID), url.Values{"notes": {"x"}}, e.cookie()), http.StatusNotFound)

	// Delete: the book stays, no longer owned.
	wantRedirect(t, post(t, e.mux, copyPath+"/delete", nil, e.cookie()), path)
	d, err := lib.Get(t.Context(), e.user.ID, id)
	if err != nil || d.Owned() {
		t.Fatalf("after delete: %+v, %v", d, err)
	}
	wantHTML(t, post(t, e.mux, copyPath+"/delete", nil, e.cookie()), http.StatusNotFound)
}

func TestRemoveFromLibrary(t *testing.T) {
	e := newTestEnv(t)
	id := e.insertBook(t, "Dune")
	path := fmt.Sprintf("/books/%d", id)
	lib := library.New(e.db)
	if _, err := lib.AddCopy(t.Context(), e.user.ID, id, library.CopyInput{}); err != nil {
		t.Fatal(err)
	}

	rec := post(t, e.mux, path+"/library/delete", nil, e.hx())
	if rec.Code != http.StatusNoContent || rec.Header().Get("HX-Redirect") != "/library" {
		t.Fatalf("HTMX remove: %d, HX-Redirect %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}
	if _, err := lib.Get(t.Context(), e.user.ID, id); err == nil {
		t.Fatal("still in the library")
	}
	// Removing again is harmless.
	wantRedirect(t, post(t, e.mux, path+"/library/delete", nil, e.cookie()), "/library")
}
