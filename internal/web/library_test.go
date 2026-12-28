package web

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
)

func sampleLibrary() libraryData {
	return libraryData{
		Tabs: []statusTab{{Label: "All", Href: "/library", Current: true}},
		Items: []library.Entry{{
			Book:   books.Book{ID: 1, Title: "Dune", Authors: []string{"Frank Herbert"}, CoverURL: "https://covers.example/1.jpg"},
			Status: library.StatusRead, Rating: 4, CopyCount: 1,
		}},
		Filter:  libraryFilter{Status: "read", Shelf: 2, Tag: 3},
		Shelves: []library.Collection{{ID: 2, Name: "SF"}},
		Tags:    []library.Collection{{ID: 3, Name: "fav"}},
		Older:   "/library?cursor=x",
	}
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
	if _, _, err := lib.Update(t.Context(), e.user.ID, dune, library.Patch{Status: &read, Rating: new(library.Rating(4.5))}); err != nil {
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
		"Frank Herbert", `<span class="badge status-read">Read</span>`, `aria-label="Rated 4.5 out of 5">★★★★½</span>`, `<span class="badge owned">Owned</span>`)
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

func TestStars(t *testing.T) {
	for rating, want := range map[library.Rating]string{
		0: "", 0.01: "½☆☆☆☆", 0.5: "½☆☆☆☆", 1: "★☆☆☆☆", 1.5: "★½☆☆☆", 2: "★★☆☆☆", 2.5: "★★½☆☆",
		3: "★★★☆☆", 3.5: "★★★½☆", 3.7: "★★★½☆", 3.8: "★★★★☆", 4: "★★★★☆", 4.5: "★★★★½", 4.9: "★★★★★", 5: "★★★★★",
	} {
		if got := stars(rating); got != want {
			t.Errorf("stars(%v) = %q, want %q", rating, got, want)
		}
	}
}

func TestRatingText(t *testing.T) {
	for rating, want := range map[library.Rating]string{
		0.001: "0.01", 1: "1", 3.7: "3.7", 4.5: "4.5", 3.6666666666666665: "3.67", 5: "5",
	} {
		if got := ratingText(rating); got != want {
			t.Errorf("ratingText(%v) = %q, want %q", rating, got, want)
		}
	}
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
	i := strings.Index(body, `<p class="pager"><a class="lone-link" href="`)
	if i < 0 {
		t.Fatal("no Older link on a full page")
	}
	href := body[i+len(`<p class="pager"><a class="lone-link" href="`):]
	href = strings.ReplaceAll(href[:strings.Index(href, `"`)], "&amp;", "&")
	body = wantHTML(t, get(t, e.mux, href, e.cookie()), http.StatusOK)
	wantContains(t, body, "Book 000")
	wantNotContains(t, body, "Book 001", "Older books")
}
