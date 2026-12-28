package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
)

func sampleBook() bookData {
	errs := fieldErrors{"status": "bad", "rating": "bad", "started_on": "bad", "finished_on": "bad", "notes": "bad"}
	cv := newCopyView(1, 7, copyForm{Format: "hardcover", Condition: "good", Signed: true, AcquiredOn: "2020-01-01", Notes: "n"})
	cv.Errors = fieldErrors{"format": "bad", "book_id": "bad"}
	cv.Editions = []books.Book{{ID: 1, Publisher: "Ace"}, {ID: 9, ISBN13: "9780306406157"}}
	return bookData{
		Book:      books.Book{ID: 1, ISBN13: "9780441013593", Title: "Dune", Authors: []string{"Frank Herbert"}, Publisher: "Ace", PublishedYear: 1965, PageCount: 600},
		InLibrary: true,
		Entry: library.Detail{
			Entry:  library.Entry{Status: library.StatusReading, Rating: 3, CopyCount: 1},
			Copies: []library.Copy{{ID: 7, BookID: 1}},
		},
		Answer:   answer{Heading: "You don't own this", Lead: "It looks like", Match: "Dune", Detail: "ebook", Buy: true, Add: true},
		Matches:  []matchView{{Book: books.Book{ID: 5, Title: "Dune"}, JoinsEntries: true}, {Book: books.Book{ID: 6, Title: "Dune"}, Detail: "ebook"}},
		Editions: cv.Editions, MayLink: true, Scanned: true,
		Statuses: library.Statuses, Ratings: ratingChoices(3),
		EntryForm: entryForm{Rating: "3"}, EntryErrors: errs,
		CopyViews: []copyView{cv}, NewCopy: newCopyView(1, 0, copyForm{}),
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
	wantRedirect(t, post(t, e.mux, path+"/entry", url.Values{"status": {"reading"}}, e.cookie()), path+"?notice=saved")
	wantContains(t, wantHTML(t, get(t, e.mux, path+"?notice=saved", e.cookie()), http.StatusOK), `role="status">Saved.</p>`)
	wantRedirect(t, post(t, e.mux, path+"/entry", url.Values{
		"rating": {"5"}, "started_on": {"2024-01-02"}, "finished_on": {""}, "notes": {"line 1\r\nline 2"},
	}, e.cookie()), path+"?notice=saved")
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
	wantContains(t, body, `<section id="entry"`, "Rating must be a number above 0, up to 5.")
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

// TestStaleEntryForm saves a page that was opened before another reading was
// added: the new one stays as it is.
func TestStaleEntryForm(t *testing.T) {
	e := newTestEnv(t)
	id := e.insertBook(t, "Dune")
	path := fmt.Sprintf("/books/%d", id)
	lib := library.New(e.db)
	add := func(started string) library.Reading {
		t.Helper()
		r, err := lib.AddReading(t.Context(), e.user.ID, id, library.ReadingDates{StartedOn: started})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	old := add("2019-01-01")
	hidden := fmt.Sprintf(`name="reading" value="%d"`, old.ID)
	wantContains(t, wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK), hidden)
	newer := add("2025-01-01")
	form := url.Values{"reading": {fmt.Sprint(old.ID)}, "rating": {"4"}, "started_on": {"2019-01-01"}, "finished_on": {"2019-02-01"}, "notes": {""}}
	wantRedirect(t, post(t, e.mux, path+"/entry", form, e.cookie()), path+"?notice=saved")
	d, err := lib.Get(t.Context(), e.user.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Readings) != 2 || d.Readings[0] != newer || d.Readings[1].FinishedOn != "2019-02-01" || d.Rating != 4 {
		t.Errorf("entry = %+v, want the 2025 reading unchanged", d)
	}

	// An error keeps the reading that the form was for.
	form.Set("finished_on", "2019-02-30")
	wantContains(t, wantHTML(t, post(t, e.mux, path+"/entry", form, e.hx()), http.StatusUnprocessableEntity), hidden)
	for _, reading := range []string{"999", "x"} {
		form = url.Values{"reading": {reading}, "started_on": {"2024-01-01"}}
		wantHTML(t, post(t, e.mux, path+"/entry", form, e.hx()), http.StatusNotFound)
	}
}

// TestRatingChoices checks that the form offers every half, and keeps a
// stored rating between two of them when only the notes change.
func TestRatingChoices(t *testing.T) {
	e := newTestEnv(t)
	id := e.insertBook(t, "Dune")
	path := fmt.Sprintf("/books/%d", id)
	lib := library.New(e.db)
	set := func(r library.Rating) string {
		if _, _, err := lib.Update(t.Context(), e.user.ID, id, library.Patch{Rating: &r}); err != nil {
			t.Fatal(err)
		}
		return wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	}

	body := set(4.5)
	wantContains(t, body, `<option value="0.5">0.5 stars</option>`, `<option value="1">1 star</option>`,
		`<option value="4.5" selected>4.5 stars</option>`, `<option value="5">5 stars</option>`)
	if n := strings.Count(body, " stars</option>"); n != 9 {
		t.Errorf("%d options besides none and 1 star, want 9", n)
	}

	wantContains(t, set(3.7), `<option value="3.7" selected>3.7 stars</option>`)
	wantRedirect(t, post(t, e.mux, path+"/entry", url.Values{"rating": {"3.7"}, "notes": {"new"}}, e.cookie()), path+"?notice=saved")
	if d, err := lib.Get(t.Context(), e.user.ID, id); err != nil || d.Rating != 3.7 || d.Notes != "new" {
		t.Errorf("entry = %+v, %v", d.Entry, err)
	}

	// Many decimals are cut for people, not in what the form sends.
	wantContains(t, set(3.6666666666666665), `<option value="3.6666666666666665" selected>3.67 stars</option>`)

	// A rejected form keeps it too, even if the stored rating changed since.
	set(4)
	body = wantHTML(t, post(t, e.mux, path+"/entry", url.Values{"rating": {"3.7"}, "started_on": {"2024-02-30"}}, e.cookie()), http.StatusUnprocessableEntity)
	wantContains(t, body, `<option value="3.7" selected>`)

	for _, bad := range []string{"NaN", "five", "-1"} {
		wantHTML(t, post(t, e.mux, path+"/entry", url.Values{"rating": {bad}}, e.cookie()), http.StatusUnprocessableEntity)
	}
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

	body := wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	wantContains(t, body, "everything you recorded about <cite>Dune</cite>", "status, rating, dates and notes",
		"all your copies and their details", "its shelves and tags")
	other := e.insertBook(t, "Dune")
	if err := lib.JoinWorks(t.Context(), other, id, nil); err != nil {
		t.Fatal(err)
	}
	wantContains(t, wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK), "all your copies, of every edition, and their details")

	const removed = "/library?notice=removed"
	wantRedirect(t, post(t, e.mux, path+"/library/delete", nil, e.cookie()), removed)
	if _, err := lib.Get(t.Context(), e.user.ID, id); err == nil {
		t.Fatal("still in the library")
	}
	// Removing again is harmless.
	wantRedirect(t, post(t, e.mux, path+"/library/delete", nil, e.cookie()), removed)
	wantContains(t, wantHTML(t, get(t, e.mux, removed, e.cookie()), http.StatusOK), `role="status">Book removed from your library.`)
	wantNotContains(t, wantHTML(t, get(t, e.mux, "/library", e.cookie()), http.StatusOK), "Book removed")
}

// TestDeletingTakesTwoSteps checks that every delete button is inside a
// closed <details> that says it can't be undone, so that one press never
// deletes anything, with or without JavaScript.
func TestDeletingTakesTwoSteps(t *testing.T) {
	e := newTestEnv(t)
	id := e.insertBook(t, "Dune")
	path := fmt.Sprintf("/books/%d", id)
	for _, p := range []string{"/shelves", "/tags"} {
		wantRedirect(t, post(t, e.mux, path+p, url.Values{"name": {"SF"}}, e.cookie()), path+"?notice=saved")
	}
	for range 2 {
		wantRedirect(t, post(t, e.mux, path+"/copies", nil, e.cookie()), path+"?notice=saved")
	}
	fold := regexp.MustCompile(`(?s)<details[^>]*>.*?</details>`)
	deleteForm := regexp.MustCompile(`(?s)<form[^>]* action="[^"]*/delete".*?</form>`)
	for page, want := range map[string]int{path: 3, "/shelves": 1, "/tags": 1} {
		body := wantHTML(t, get(t, e.mux, page, e.cookie()), http.StatusOK)
		wantNotContains(t, body, "hx-confirm", ` form="`) // a form= button could submit from outside the fold
		n := 0
		for _, f := range fold.FindAllString(body, -1) {
			if !deleteForm.MatchString(f) {
				continue
			}
			n++
			tag, _, _ := strings.Cut(f, ">")
			if strings.Contains(tag, "open") {
				t.Errorf("%s: a delete button shows at once: %s", page, tag)
			}
			wantContains(t, f, "This can't be undone.", `class="button-danger"`)
		}
		outside := fold.ReplaceAllString(body, "")
		if n != want || deleteForm.MatchString(outside) || strings.Contains(outside, "button-danger") {
			t.Errorf("%s: %d deletes in folds, want %d and none outside", page, n, want)
		}
	}
}

// htmxForm is a form tag's HTMX attributes. Targets and selects are ids.
type htmxForm struct{ post, target, sel, oob, swap string }

var (
	formTag  = regexp.MustCompile(`(?s)<form [^>]*hx-post=[^>]*>`)
	formAttr = regexp.MustCompile(`([a-z-]+)="([^"]*)"`)
)

func htmxForms(body string) []htmxForm {
	var forms []htmxForm
	for _, tag := range formTag.FindAllString(body, -1) {
		attr := map[string]string{}
		for _, m := range formAttr.FindAllStringSubmatch(tag, -1) {
			attr[m[1]] = m[2]
		}
		forms = append(forms, htmxForm{
			attr["hx-post"], attr["hx-target"], attr["hx-select"], attr["hx-select-oob"], attr["hx-swap"],
		})
	}
	return forms
}

// element returns the part of body from the start of the element with this
// id ("#copies") to the first closing tag of its kind.
func element(t *testing.T, body, id string) string {
	t.Helper()
	m := regexp.MustCompile(`<([a-z]+) [^>]*id="` + regexp.QuoteMeta(strings.TrimPrefix(id, "#")) + `"`).FindStringSubmatchIndex(body)
	if m == nil {
		t.Fatalf("no element %s in:\n%s", id, body)
	}
	rest := body[m[0]:]
	end := strings.Index(rest, "</"+body[m[2]:m[3]]+">")
	return rest[:end]
}

// TestBookFormsSwapThemselves submits every HTMX form of the book page and
// checks that the page and the answer both have the parts it swaps, and
// that no part holds a field of another form: that field's unsaved text
// would be lost.
func TestBookFormsSwapThemselves(t *testing.T) {
	e := newTestEnv(t)
	lib := library.New(e.db)
	id := e.insertBook(t, "Dune")
	path := fmt.Sprintf("/books/%d", id)
	for range 2 {
		if _, err := lib.AddCopy(t.Context(), e.user.ID, id, library.CopyInput{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := lib.AddToNamedCollection(t.Context(), e.user.ID, library.Shelf, "SF", id); err != nil {
		t.Fatal(err)
	}
	page := wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)

	forms := htmxForms(page)
	if len(forms) != 10 { // status, details, 1 shelf, 2 "new" boxes, 2 x 2 copy forms, new copy
		t.Fatalf("found %d HTMX forms: %+v", len(forms), forms)
	}
	for _, f := range forms {
		element(t, page, f.target)
		rec := post(t, e.mux, f.post, url.Values{"on": {"1"}, "name": {"new"}}, e.hx())
		answer := wantHTML(t, rec, http.StatusOK)

		if f.swap != "delete" {
			if f.sel != f.target {
				t.Errorf("%s: hx-select %q, want the target %q", f.post, f.sel, f.target)
			}
			part := element(t, answer, f.sel)
			if strings.Contains(part, "<input") || strings.Contains(part, "<textarea") {
				if n := strings.Count(part, "<form"); n != 1 || !strings.HasPrefix(part, "<form") {
					t.Errorf("%s swaps fields of another form:\n%s", f.post, part)
				}
			}
		}
		for _, oob := range strings.Split(f.oob, ",") {
			if oob != "" {
				element(t, page, oob)
				wantNotContains(t, element(t, answer, oob), "<input", "<textarea", "<select")
			}
		}
	}
}

// TestBookButtonsHaveIDs checks what HTMX needs to put the focus back on
// the pressed button after a swap.
func TestBookButtonsHaveIDs(t *testing.T) {
	var buf strings.Builder
	w := newTestWeb(t)
	if err := w.pages["book"].ExecuteTemplate(&buf, "content", view{Data: sampleBook()}); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, m := range regexp.MustCompile(`\sid="([^"]*)"`).FindAllStringSubmatch(buf.String(), -1) {
		if ids[m[1]] {
			t.Errorf("id %q is used twice", m[1])
		}
		ids[m[1]] = true
	}
	for _, b := range regexp.MustCompile(`<button[^>]*>`).FindAllString(buf.String(), -1) {
		if !strings.Contains(b, `id="`) {
			t.Errorf("button without an id: %s", b)
		}
	}
}

// TestBookFormStatus checks two things feedback.js relies on. A status with
// an id would lose its colour, because HTMX restores the old class after a
// swap. A form that adds something must not say "Save again" when it was
// changed during the save: that would add it twice.
func TestBookFormStatus(t *testing.T) {
	var buf strings.Builder
	if err := newTestWeb(t).pages["book"].ExecuteTemplate(&buf, "content", view{Data: sampleBook()}); err != nil {
		t.Fatal(err)
	}
	for _, tag := range regexp.MustCompile(`<[a-z]+ [^>]*class="form-status"[^>]*>`).FindAllString(buf.String(), -1) {
		if strings.Contains(tag, " id=") {
			t.Errorf("status with an id: %s", tag)
		}
	}
	for _, id := range []string{"add-copy", "shelves-add", "tags-add"} {
		wantContains(t, element(t, buf.String(), id), ` data-changed="`)
	}
}
