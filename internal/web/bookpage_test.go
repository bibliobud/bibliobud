package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
)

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

// TestBookPageSource checks the label of every source a book can have:
// add new books.Source constants here.
func TestBookPageSource(t *testing.T) {
	e := newTestEnv(t)
	for source, label := range map[string]string{
		books.SourceOpenLibrary: "Open Library",
		books.SourceManual:      "Added by hand",
		books.SourceGoodreads:   "Goodreads import",
		books.SourceHardcover:   "Hardcover import",
	} {
		b, err := e.web.books.Add(t.Context(), books.NewBook{Title: "Dune", Source: source})
		if err != nil {
			t.Fatal(err)
		}
		body := wantHTML(t, get(t, e.mux, fmt.Sprintf("/books/%d", b.ID), e.cookie()), http.StatusOK)
		wantContains(t, body, "<dt>Source</dt><dd>"+label+"</dd>")
	}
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

// TestUpdateEntryRefill checks that a rejected details form shows every
// posted field again, notes with LF line endings.
func TestUpdateEntryRefill(t *testing.T) {
	e := newTestEnv(t)
	id := e.insertBook(t, "Dune")
	if _, _, err := library.New(e.db).Add(t.Context(), e.user.ID, id); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/books/%d/entry", id)
	form := url.Values{
		"rating": {"2"}, "started_on": {"2024-02-30"}, "finished_on": {"2024-03-01"}, "notes": {"a\r\nb"},
	}
	for _, h := range []map[string]string{e.cookie(), e.hx()} {
		body := wantHTML(t, post(t, e.mux, path, form, h), http.StatusUnprocessableEntity)
		wantContains(t, body, "Start date must be a date written YYYY-MM-DD.",
			`<option value="2" selected>`, `value="2024-02-30"`, `value="2024-03-01"`, ">a\nb</textarea>")
	}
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
