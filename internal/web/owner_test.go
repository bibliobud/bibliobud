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

// The owner joins and separates books that someone else has: first a page
// that says who is affected, then the change.
func TestOwnerJoinsAndSeparates(t *testing.T) {
	e := newTestEnv(t)
	lib := library.New(e.db)
	hard, paper := e.insertBook(t, "Dune"), e.insertBook(t, "Dune")
	other, _ := authtest.Login(t, e.db)
	for _, id := range []int64{hard, paper} {
		if _, err := lib.AddCopy(t.Context(), other.ID, id, library.CopyInput{}); err != nil {
			t.Fatal(err)
		}
	}
	third, _ := authtest.Login(t, e.db)
	if _, _, err := lib.Add(t.Context(), third.ID, hard); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/books/%d", paper)
	page := func(p string) string {
		t.Helper()
		return wantHTML(t, get(t, e.mux, p, e.cookie()), http.StatusOK)
	}

	// "Same book" opens the page instead of linking.
	body := page(path + "?from=scan")
	wantContains(t, body, `<form method="get" action="`+path+`/join">`, `name="from" value="scan"`,
		fmt.Sprintf(`name="same_as" value="%d"`, hard), "first shows how many people it affects")
	joinURL := fmt.Sprintf("%s/join?same_as=%d", path, hard)
	body = page(joinURL + "&from=scan")
	wantContains(t, body, "1 person has this in their library", "1 person has both, so their two entries become one",
		"back up the database first", `href="`+path+`?from=scan">Go back`, fmt.Sprintf(`name="edition" value="%d"`, hard), fmt.Sprintf(`name="edition" value="%d"`, paper))

	// Each number of people is under its own book, the one being joined first.
	if one, two := strings.Index(body, "1 person has this in"), strings.Index(body, "2 people have this in"); one < 0 || two < one {
		t.Errorf("1 person at %d, 2 people at %d", one, two)
	}

	// So does a page from before the other person had the book.
	wantRedirect(t, post(t, e.mux, path+"/work", url.Values{"same_as": {fmt.Sprint(hard)}}, e.cookie()), joinURL)
	wantRedirect(t, post(t, e.mux, path+"/work?from=scan", url.Values{"same_as": {fmt.Sprint(hard)}}, e.cookie()), joinURL+"&from=scan")

	// An out-of-date form is shown again.
	form := url.Values{"same_as": {fmt.Sprint(hard)}, "from": {"scan"}, "both": {"1"}, "edition": {fmt.Sprint(paper)}}
	body = wantHTML(t, post(t, e.mux, path+"/join", form, e.cookie()), http.StatusConflict)
	wantContains(t, body, "Nothing was changed", "Join books", `name="from" value="scan"`)

	form.Add("edition", fmt.Sprint(hard))
	for _, both := range []string{"0", ""} { // somebody has added the second book since
		form.Set("both", both)
		body = wantHTML(t, post(t, e.mux, path+"/join", form, e.cookie()), http.StatusConflict)
		wantContains(t, body, "Nothing was changed", `name="both" value="1"`)
	}
	form.Set("both", "1")
	for range 2 {
		wantRedirect(t, post(t, e.mux, path+"/join", form, e.cookie()), path+"?notice=joined&from=scan")
	}
	wantContains(t, page(path+"?notice=joined&from=scan"), "Books joined.", "Scan another")
	wantRedirect(t, get(t, e.mux, joinURL, e.cookie()), path) // nothing left to join
	body = page(path)
	wantContains(t, body, path+"/separate", "Look for another book")

	body = page(path + "/separate")
	wantContains(t, body, "1 person has this edition", "1 person has other editions too, and will have two entries")
	wantHTML(t, post(t, e.mux, path+"/separate", nil, e.cookie()), http.StatusConflict)
	for range 2 {
		wantRedirect(t, post(t, e.mux, path+"/separate", url.Values{"edition": form["edition"]}, e.cookie()), path+"?notice=separated")
	}
	wantContains(t, page(path+"?notice=separated"), "a book of its own now")
	wantRedirect(t, get(t, e.mux, path+"/separate", e.cookie()), path)

	// From the list of duplicates, and back to it.
	body = page("/duplicates")
	wantContains(t, body, joinURL+"&amp;from=duplicates")
	wantContains(t, page(joinURL+"&from=duplicates"), `href="/duplicates">Go back`)
	form.Set("from", "duplicates")
	wantRedirect(t, post(t, e.mux, path+"/join", form, e.cookie()), "/duplicates?notice=joined")
	wantContains(t, page("/duplicates?notice=joined"), "Books joined.", "No duplicates found")
	wantNotContains(t, page("/duplicates"), "These look like")

	for _, p := range []string{"/books/9999/join?same_as=1", path + "/join", path + "/join?same_as=9999", "/books/9999/separate"} {
		wantHTML(t, get(t, e.mux, p, e.cookie()), http.StatusNotFound)
	}
	for _, p := range []string{path + "/join", "/books/9999/separate"} {
		wantHTML(t, post(t, e.mux, p, nil, e.cookie()), http.StatusNotFound)
	}
}

func TestOwnerPagesForOthers(t *testing.T) {
	e := newTestEnv(t)
	hard, paper := e.insertBook(t, "Dune"), e.insertBook(t, "Dune")
	if err := library.New(e.db).JoinWorks(t.Context(), paper, hard, nil); err != nil {
		t.Fatal(err)
	}
	settings := func() string { return wantHTML(t, get(t, e.mux, "/settings", e.cookie()), http.StatusOK) }
	wantContains(t, settings(), `href="/duplicates"`)
	e.useOrdinaryUser(t)
	wantNotContains(t, settings(), `href="/duplicates"`)

	path := fmt.Sprintf("/books/%d", paper)
	wantNotContains(t, wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK), "Separate this edition", "Look for another book")
	for _, p := range []string{path + "/join?same_as=1", path + "/separate", "/duplicates"} {
		wantHTML(t, get(t, e.mux, p, e.cookie()), http.StatusForbidden)
	}
	for _, p := range []string{path + "/join", path + "/separate"} {
		wantHTML(t, post(t, e.mux, p, nil, e.cookie()), http.StatusForbidden)
	}
}

// Three copies of one book are three pairs, and each link says which one it
// compares.
func TestCompareLinksHaveNames(t *testing.T) {
	e := newTestEnv(t)
	for year := 2001; year <= 2003; year++ {
		id := e.insertBook(t, "Dune")
		if _, err := e.db.ExecContext(t.Context(), `UPDATE books SET publisher = 'Ace', published_year = $1, isbn13 = NULL WHERE id = $2`, year, id); err != nil {
			t.Fatal(err)
		}
	}
	body := wantHTML(t, get(t, e.mux, "/duplicates", e.cookie()), http.StatusOK)
	wantContains(t, body, "Dune: Ace 2002 and Ace 2001<", "Dune: Ace 2003 and Ace 2001<", "Dune: Ace 2003 and Ace 2002<")
}
