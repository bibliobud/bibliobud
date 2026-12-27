package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/library"
)

func TestCopiesPages(t *testing.T) {
	e := newTestEnv(t)
	id := e.insertBook(t, "Dune")
	path := fmt.Sprintf("/books/%d", id)
	lib := library.New(e.db)

	// Adding a copy adds the book to the library.
	wantRedirect(t, post(t, e.mux, path+"/copies", url.Values{
		"format": {"paperback"}, "condition": {"very_good"}, "signed": {"1"}, "acquired_on": {"2020-05-01"}, "notes": {"gift"},
	}, e.cookie()), path+"?notice=saved")
	d, err := lib.Get(t.Context(), e.user.ID, id)
	if err != nil || len(d.Copies) != 1 {
		t.Fatalf("copies = %v, %v", d.Copies, err)
	}
	c := d.Copies[0]
	if c.Format != "paperback" || c.Condition != "very_good" || !c.Signed || c.AcquiredOn != "2020-05-01" || c.Notes != "gift" {
		t.Fatalf("copy = %+v", c)
	}
	body := wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	wantContains(t, body, `<option value="paperback" selected>Paperback</option>`, `<option value="very_good" selected>Very good</option>`)

	// HTMX add with an error: the copies section with the message.
	body = wantHTML(t, post(t, e.mux, path+"/copies", url.Values{"format": {"scroll"}}, e.hx()), http.StatusUnprocessableEntity)
	wantContains(t, body, `<section id="copies"`, `aria-invalid="true" aria-describedby="new-copy-format-error"`,
		`id="new-copy-format-error">Format is not one of the allowed values.</p>`)

	// HTMX add: the new copy comes separately, to go at the end of the list.
	body = wantHTML(t, post(t, e.mux, path+"/copies", url.Values{"notes": {"second"}}, e.hx()), http.StatusOK)
	added := element(t, body, "#copy-2")
	wantContains(t, body, `<ul hx-swap-oob="beforeend:#copy-list">`+"\n"+`<li id="copy-2"`)
	wantContains(t, added, `value="second"`)
	if err := lib.DeleteCopy(t.Context(), e.user.ID, 2); err != nil {
		t.Fatal(err)
	}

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

	// Delete: the page names the copy, the saved form's answer too. The book
	// stays, no longer owned.
	wantContains(t, element(t, body, fmt.Sprintf("#copy-%d-delete", c.ID)), "this copy (hardcover, Chilton",
		"its condition, date and notes, and whether it is signed", "The book stays in your library.")
	wantRedirect(t, post(t, e.mux, copyPath+"/delete", nil, e.cookie()), path+"?notice=copy-deleted")
	wantContains(t, wantHTML(t, get(t, e.mux, path+"?notice=copy-deleted", e.cookie()), http.StatusOK), `role="status">Copy deleted.`)
	d, err = lib.Get(t.Context(), e.user.ID, id)
	if err != nil || d.Owned() {
		t.Fatalf("after delete: %+v, %v", d, err)
	}
	wantHTML(t, post(t, e.mux, copyPath+"/delete", nil, e.cookie()), http.StatusNotFound)
}

// TestCopyAddedThenDeleted covers a copy that is deleted elsewhere before the
// answer to adding it is rendered: there is no newest copy to show.
func TestCopyAddedThenDeleted(t *testing.T) {
	var buf strings.Builder
	data := sampleBook()
	data.CopyViews = nil
	if err := newTestWeb(t).pages["book"].ExecuteTemplate(&buf, "copy-added", view{Data: data}); err != nil {
		t.Fatal(err)
	}
	wantContains(t, buf.String(), `<ul hx-swap-oob="beforeend:#copy-list"></ul>`)
}

// The page of any edition lists and edits the copies of all of them.
func TestCopiesOfAnotherEdition(t *testing.T) {
	e := newTestEnv(t)
	hard, paper, other := e.insertBook(t, "Dune"), e.insertBook(t, "Dune"), e.insertBook(t, "Emma")
	lib := library.New(e.db)
	b, err := lib.AddCopy(t.Context(), e.user.ID, paper, library.CopyInput{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := lib.Add(t.Context(), e.user.ID, hard); err != nil {
		t.Fatal(err)
	}
	if err := lib.JoinWorks(t.Context(), paper, hard, nil); err != nil {
		t.Fatal(err)
	}
	path := func(book int64) string { return fmt.Sprintf("/books/%d/copies/%d", book, b.ID) }
	wantRedirect(t, post(t, e.mux, path(hard), url.Values{"format": {"ebook"}}, e.cookie()), fmt.Sprintf("/books/%d?notice=saved", hard))
	c, err := lib.Copy(t.Context(), e.user.ID, b.ID)
	if err != nil || c.Format != "ebook" || c.BookID != paper {
		t.Errorf("copy = %+v, %v; want an ebook, still of the paperback", c, err)
	}
	if w := post(t, e.mux, path(other), url.Values{"format": {"other"}}, e.cookie()); w.Code != http.StatusNotFound {
		t.Errorf("under another book: status %d, want 404", w.Code)
	}
	wantRedirect(t, post(t, e.mux, path(hard)+"/delete", nil, e.cookie()), fmt.Sprintf("/books/%d?notice=copy-deleted", hard))
}
