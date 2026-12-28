package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
)

// TestNewAnswer has every row of "The answer" in docs/style-guide.md, and
// the cases of "Likely matches".
func TestNewAnswer(t *testing.T) {
	page := books.Book{ID: 1, Title: "Winters", Publisher: "Dunmore House", PublishedYear: 2007}
	hard := books.Book{ID: 2, Title: "Nine Winters", Publisher: "Larkspur Press", PublishedYear: 1999}
	bare := books.Book{ID: 3, Title: "Nine Winters", ISBN13: "9780306406157"}
	editions := []books.Book{page, hard, bare}
	copyOf := func(b books.Book, format string) library.Copy { return library.Copy{BookID: b.ID, Format: format} }
	entry := func(status library.Status, copies ...library.Copy) library.Detail {
		return library.Detail{Entry: library.Entry{Status: status}, Copies: copies}
	}
	owned := []library.Match{{Editions: []books.Book{hard}, InLibrary: true, Shown: hard, Copies: []library.Copy{copyOf(hard, "hardcover")}}}
	inLibrary := []library.Match{{Editions: []books.Book{hard}, InLibrary: true, Shown: hard}}
	onServer := []library.Match{{Editions: []books.Book{hard}, Shown: hard}}

	for name, tt := range map[string]struct {
		inLibrary bool
		d         library.Detail
		matches   []library.Match
		want      answer
	}{
		"own this": {true, entry(library.StatusRead, copyOf(page, "hardcover"), copyOf(page, "ebook"), copyOf(page, "ebook")), nil,
			answer{Owned: true, Heading: "You own this", Text: "3 copies: hardcover, ebook"}},
		"own this, no details": {true, entry(library.StatusNone, copyOf(page, "")), nil,
			answer{Owned: true, Heading: "You own this", Text: "1 copy"}},
		"own this and another": {true, entry(library.StatusNone, copyOf(page, ""), copyOf(hard, "ebook")), nil,
			answer{Owned: true, Heading: "You own this", Text: "1 copy. Also: ebook, Larkspur Press 1999"}},
		"own others": {true, entry(library.StatusNone, copyOf(hard, "hardcover"), copyOf(bare, "")), nil,
			answer{Owned: true, Heading: "You own another edition", Text: "Hardcover, Larkspur Press 1999; ISBN 9780306406157", Buy: true}},
		"no copy": {true, entry(library.StatusWanted), nil,
			answer{Heading: "You don't own this", Text: "It is in your library: Want to read", Buy: true}},
		"no copy, no status": {true, entry(library.StatusNone), nil,
			answer{Heading: "You don't own this", Text: "It is in your library.", Buy: true}},
		"no copy, match owned": {true, entry(library.StatusNone), owned,
			answer{Heading: "You don't own this", Text: "It is in your library.", Buy: true,
				Lead: "You may own another edition:", Match: "Nine Winters", Detail: "hardcover, Larkspur Press 1999"}},
		"new, match owned": {false, library.Detail{}, owned,
			answer{Heading: "You may own another edition", Add: true,
				Lead: "It looks like", Match: "Nine Winters", Detail: "hardcover, Larkspur Press 1999"}},
		"new, match in library": {false, library.Detail{}, inLibrary,
			answer{Heading: "This may already be in your library", Add: true, Lead: "It looks like", Match: "Nine Winters"}},
		"new, match on server": {false, library.Detail{}, onServer,
			answer{Heading: "Not in your library", Add: true,
				Lead: "It may be another edition of a book on this server:", Match: "Nine Winters"}},
		"new": {false, library.Detail{}, nil, answer{Heading: "Not in your library", Add: true}},
	} {
		if got := newAnswer(page, tt.inLibrary, tt.d, editions, tt.matches); got != tt.want {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, tt.want)
		}
	}
}

// Scan a second edition, link it, buy it twice and choose what is shown,
// all without JavaScript.
func TestLinkEdition(t *testing.T) {
	e := newTestEnv(t)
	e.useOrdinaryUser(t)
	lib := library.New(e.db)
	hard, paper := e.insertBook(t, "Dune"), e.insertBook(t, "Dune: A Novel")
	if _, err := lib.AddCopy(t.Context(), e.user.ID, hard, library.CopyInput{Format: "hardcover"}); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/books/%d", paper)
	page := func(p string) string {
		t.Helper()
		return wantHTML(t, get(t, e.mux, p, e.cookie()), http.StatusOK)
	}

	body := page(path + "?from=scan")
	wantContains(t, body, "You may own another edition", "Different book: add it", `href="/scan">Scan another`,
		fmt.Sprintf(`action="%s/work?from=scan"`, path), fmt.Sprintf(`name="same_as" value="%d"`, hard), "Link another edition")
	wantNotContains(t, body, "answer-box owned", "I bought it")

	wantRedirect(t, post(t, e.mux, path+"/work?from=scan", url.Values{"same_as": {fmt.Sprint(hard)}}, e.cookie()), path+"?notice=linked&from=scan")
	body = page(path + "?notice=linked&from=scan")
	wantContains(t, body, "Linked.", "answer-box owned", "You own another edition", "I bought it", "Show this edition in my library", "Scan another")
	wantNotContains(t, body, "Link another edition", "Same book")

	for range 2 {
		wantRedirect(t, post(t, e.mux, path+"/bought", nil, e.cookie()), path+"?notice=bought")
	}
	wantContains(t, page(path), "You own this", "1 copy. Also: hardcover, Chilton")
	d, err := lib.Get(t.Context(), e.user.ID, paper)
	if err != nil || len(d.Copies) != 2 || d.Book.ID != hard {
		t.Fatalf("entry = %+v, %v", d, err)
	}

	wantRedirect(t, post(t, e.mux, path+"/edition", nil, e.cookie()), path+"?notice=shown")
	body = page(path)
	wantContains(t, body, "(this page), shown in your library")
	wantNotContains(t, body, "Show this edition")

	// A copy's edition can be corrected, but not to another book.
	copyPath := fmt.Sprintf("%s/copies/%d", path, d.Copies[1].ID)
	wantContains(t, body, `name="book_id"`)
	wantRedirect(t, post(t, e.mux, copyPath, url.Values{"book_id": {fmt.Sprint(hard)}}, e.cookie()), path+"?notice=saved")
	wantContains(t, page(path), "You own another edition")
	other := e.insertBook(t, "Emma")
	for _, bad := range []string{fmt.Sprint(other), "x"} {
		body = wantHTML(t, post(t, e.mux, copyPath, url.Values{"book_id": {bad}}, e.cookie()), http.StatusUnprocessableEntity)
		wantContains(t, body, "-edition-error")
	}

	// Without the field, as from a page opened before the link, it stays.
	wantRedirect(t, post(t, e.mux, copyPath, url.Values{"format": {"ebook"}}, e.cookie()), path+"?notice=saved")
	if c, err := lib.Copy(t.Context(), e.user.ID, d.Copies[1].ID); err != nil || c.BookID != hard || c.Format != "ebook" {
		t.Errorf("copy = %+v, %v", c, err)
	}
}

// An ordinary user can't link an edition that someone else has, and the page
// doesn't say why.
func TestLinkEditionOfOthers(t *testing.T) {
	e := newTestEnv(t)
	e.useOrdinaryUser(t)
	lib := library.New(e.db)
	hard, paper := e.insertBook(t, "Dune"), e.insertBook(t, "Dune")
	other, _ := authtest.Login(t, e.db)
	if _, _, err := lib.Add(t.Context(), other.ID, paper); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/books/%d", paper)
	body := wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	wantContains(t, body, "It may be another edition of a book on this server", "Add to library")
	wantNotContains(t, body, "Same book", "Different book", "Link another edition")
	body = wantHTML(t, get(t, e.mux, path+"/match", e.cookie()), http.StatusOK)
	wantContains(t, body, "can't be linked from here")
	wantNotContains(t, body, "same_as")

	body = wantHTML(t, post(t, e.mux, path+"/work", url.Values{"same_as": {fmt.Sprint(hard)}}, e.cookie()), http.StatusConflict)
	wantContains(t, body, "Not linked")
	if ok, err := lib.CanLink(t.Context(), e.user.ID, hard); err != nil || !ok {
		t.Errorf("the edition was linked: %v, %v", ok, err)
	}
}

func TestMatchPage(t *testing.T) {
	e := newTestEnv(t)
	lib := library.New(e.db)
	page, dune, emma := e.insertBook(t, "Dune"), e.insertBook(t, "Dune"), e.insertBook(t, "Emma")
	path := fmt.Sprintf("/books/%d/match", page)
	button := func(id int64) string { return fmt.Sprintf(`name="same_as" value="%d"`, id) }

	body := wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	wantContains(t, body, "Likely matches", button(dune))
	wantNotContains(t, body, button(emma), button(page), "Your two entries become one")

	body = wantHTML(t, get(t, e.mux, path+"?q=emma", e.cookie()), http.StatusOK)
	wantContains(t, body, button(emma))
	wantNotContains(t, body, button(dune))
	for _, id := range []int64{page, emma} {
		if _, _, err := lib.Add(t.Context(), e.user.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	wantContains(t, wantHTML(t, get(t, e.mux, path+"?q=emma", e.cookie()), http.StatusOK), "Your two entries become one")
	wantContains(t, wantHTML(t, get(t, e.mux, path+"?q=zzz", e.cookie()), http.StatusOK), "No other books here match “zzz”")
	wantNotContains(t, wantHTML(t, get(t, e.mux, path+"?q=dune", e.cookie()), http.StatusOK), button(page))
	wantHTML(t, get(t, e.mux, "/books/9999/match", e.cookie()), http.StatusNotFound)
	for _, bad := range []string{"", "x", "9999"} {
		wantHTML(t, post(t, e.mux, fmt.Sprintf("/books/%d/work", page), url.Values{"same_as": {bad}}, e.cookie()), http.StatusNotFound)
	}
	for _, p := range []string{"bought", "edition"} {
		wantHTML(t, post(t, e.mux, "/books/9999/"+p, nil, e.cookie()), http.StatusNotFound)
	}
}

// Several matches are listed under the box, each with its own button.
func TestSeveralMatches(t *testing.T) {
	e := newTestEnv(t)
	var last int64
	for range 7 {
		last = e.insertBook(t, "Dune")
	}
	path := fmt.Sprintf("/books/%d", last)
	body := wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	if n := strings.Count(body, `name="same_as"`); n != library.MaxMatches {
		t.Errorf("%d buttons, want %d", n, library.MaxMatches)
	}
	// The question comes before its answer.
	at := 0
	for _, part := range []string{"Likely matches", "Same book<", linkAnother, "Different book: add it", `id="editions"`} {
		i := strings.Index(body[at:], part)
		if i < 0 {
			t.Fatalf("%q is missing or too early in:\n%s", part, body)
		}
		at += i
	}

	// Someone who may not link has only one answer, so it stays on top.
	other, _ := authtest.Login(t, e.db)
	if _, _, err := library.New(e.db).Add(t.Context(), other.ID, last); err != nil {
		t.Fatal(err)
	}
	e.useOrdinaryUser(t)
	body = wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	if add, list := strings.Index(body, "Add to library"), strings.Index(body, "Likely matches"); add < 0 || add > list {
		t.Errorf("Add to library at %d, the matches at %d", add, list)
	}
}

const linkAnother = `/match">Link another edition</a>`

// The link to the match page is there once: with the likely matches if there
// are any, or else in Editions. A changed copy can move it.
func TestLinkAnotherEditionOnce(t *testing.T) {
	e := newTestEnv(t)
	id := e.insertBook(t, "Dune")
	path := fmt.Sprintf("/books/%d", id)
	check := func(when, body, in string) {
		t.Helper()
		_, editions, ok := strings.Cut(body, `<section id="editions"`)
		if !ok {
			t.Fatalf("%s: no editions section", when)
		}
		if n := strings.Count(body, linkAnother); n != 1 || strings.Contains(editions, linkAnother) != (in == "editions") {
			t.Errorf("%s: the link is there %d times, want once, in %s", when, n, in)
		}
	}
	page := func() string { return wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK) }
	check("no matches", page(), "editions")
	e.insertBook(t, "Dune")
	check("one match", page(), "answer")
	e.insertBook(t, "Dune")
	check("two matches", page(), "answer")

	check("bought", wantHTML(t, post(t, e.mux, path+"/bought", nil, e.hx()), http.StatusOK), "editions")
	check("deleted", wantHTML(t, post(t, e.mux, path+"/copies/1/delete", nil, e.hx()), http.StatusOK), "answer")
}

// Linking doesn't add the book to a library, so the message mustn't sound
// like it.
func TestLinkedNoticeIsTrue(t *testing.T) {
	e := newTestEnv(t)
	path := fmt.Sprintf("/books/%d", e.insertBook(t, "Dune"))
	page := func(notice string) string {
		return wantHTML(t, get(t, e.mux, path+"?notice="+notice, e.cookie()), http.StatusOK)
	}
	const oneOf, entry = "This is now one of the editions of a book on this server. It isn't in your library", "now share one entry"
	for _, notice := range []string{"linked", "joined"} {
		body := page(notice)
		wantContains(t, body, oneOf)
		wantNotContains(t, body, entry)
	}
	wantRedirect(t, post(t, e.mux, path+"/library", nil, e.cookie()), path)
	for _, notice := range []string{"linked", "joined"} {
		body := page(notice)
		wantContains(t, body, entry)
		wantNotContains(t, body, oneOf)
	}
}

// An HTMX save sends the answer with it, and knows the page came from a scan.
func TestAnswerAfterHTMXSave(t *testing.T) {
	e := newTestEnv(t)
	id := e.insertBook(t, "Dune")
	path := fmt.Sprintf("/books/%d", id)
	wantRedirect(t, post(t, e.mux, path+"/library", nil, e.cookie()), path)
	e.insertBook(t, "Dune") // a likely match, for "Same book"
	h := e.hx()
	h["HX-Current-URL"] = "http://localhost" + path + "?from=scan"
	body := wantHTML(t, post(t, e.mux, path+"/entry", url.Values{"status": {"read"}}, h), http.StatusOK)
	wantContains(t, body, "It is in your library: Read", "/bought?from=scan")

	// "I bought it" sends the new copy for the list, but only once.
	const newCopy = `hx-swap-oob="beforeend:#copy-list"`
	body = wantHTML(t, post(t, e.mux, path+"/bought", nil, h), http.StatusOK)
	wantContains(t, body, "You own this", newCopy, `id="copies-summary"`)
	body = wantHTML(t, post(t, e.mux, path+"/bought", nil, h), http.StatusOK)
	wantContains(t, body, "You own this")
	wantNotContains(t, body, newCopy)
}

// Search shows a book once, whatever its editions.
func TestSearchPageEditions(t *testing.T) {
	e := newTestEnv(t)
	hard, paper := e.insertBook(t, "Dune"), e.insertBook(t, "Dune")
	if err := library.New(e.db).MoveEdition(t.Context(), e.user.ID, false, paper, hard); err != nil {
		t.Fatal(err)
	}
	body := wantHTML(t, get(t, e.mux, "/search?q=dune", e.cookie()), http.StatusOK)
	wantContains(t, body, "2 editions")
	if n := strings.Count(body, `class="book-title"`); n != 1 {
		t.Errorf("%d results, want 1", n)
	}
}
