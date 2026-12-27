package web

import (
	"net/http"
	"strings"
	"testing"
)

// TestNavigation checks that every page a person needs is linked in each of
// the three layouts (see "site-nav" in layout.html), that the links work, and
// that nothing in the navigation needs a script.
func TestNavigation(t *testing.T) {
	e := newTestEnv(t)
	header := siteHeader(t, wantHTML(t, get(t, e.mux, "/users", e.cookie()), http.StatusOK))
	row, menu, found := strings.Cut(header, `<nav class="site-menu"`)
	if !found {
		t.Fatalf("no Menu in the header:\n%s", header)
	}

	wantContains(t, row,
		`<li><a href="/library">Library</a></li>`,
		`<li class="wide-only"><a href="/shelves">Shelves</a></li>`,
		`<li class="wide-only"><a href="/tags">Tags</a></li>`,
		`<li class="nav-scan"><a href="/scan">Scan</a></li>`,
		`<li class="wide-only"><a href="/settings">Settings</a></li>`,
		`<li class="narrow-only"><a href="/search">Search</a></li>`,
		`<form class="site-search wide-only" method="get" action="/search"`,
		`name="q"`,
	)
	wantContains(t, menu,
		"<details>", "<summary>Menu</summary>",
		`<li class="narrow-only"><a href="/shelves">Shelves</a></li>`,
		`<li class="narrow-only"><a href="/tags">Tags</a></li>`,
		`<li><a href="/books/new">Add a book by hand</a></li>`,
		`<li class="narrow-only"><a href="/settings">Settings</a></li>`,
		"Logged in as <strong>"+e.user.Username+"</strong>",
		`<form method="post" action="/logout"><button type="submit">Log out</button></form>`,
	)
	wantNotContains(t, header, "hx-", "<script", "aria-current")

	for _, path := range []string{"/library", "/shelves", "/tags", "/scan", "/settings", "/search", "/search?q=dune", "/books/new"} {
		wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	}
}

func TestNavigationMarksCurrentPage(t *testing.T) {
	e := newTestEnv(t)
	tests := []struct {
		path string
		want int // links to the page: 2 when it is in the row and in Menu
	}{
		{"/library", 1},
		{"/shelves", 2},
		{"/tags", 2},
		{"/scan", 1},
		{"/settings", 2},
		{"/search", 1},
		{"/books/new", 1},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			header := siteHeader(t, wantHTML(t, get(t, e.mux, tt.path, e.cookie()), http.StatusOK))
			if got := strings.Count(header, `<a href="`+tt.path+`" aria-current="page">`); got != tt.want {
				t.Errorf("%d links to %s are current, want %d", got, tt.path, tt.want)
			}
			if got := strings.Count(header, "aria-current"); got != tt.want {
				t.Errorf("%d links are current, want only the %d to %s", got, tt.want, tt.path)
			}
		})
	}
}

// Logged out there is only a link to log in, and no room kept for the bar.
func TestNavigationLoggedOut(t *testing.T) {
	e := newTestEnv(t)
	body := wantHTML(t, get(t, e.mux, "/login", nil), http.StatusOK)
	wantContains(t, siteHeader(t, body), `<li><a href="/login" aria-current="page">Log in</a></li>`)
	wantNotContains(t, body, "signed-in", "site-menu", "site-search", `href="/library"`)

	wantContains(t, wantHTML(t, get(t, e.mux, "/library", e.cookie()), http.StatusOK), `<html lang="en" class="signed-in">`)
}

// siteHeader cuts the header with the navigation out of a page.
func siteHeader(t *testing.T, body string) string {
	t.Helper()
	_, rest, ok := strings.Cut(body, `<header class="site-header">`)
	header, _, ok2 := strings.Cut(rest, "</header>")
	if !ok || !ok2 {
		t.Fatalf("no site header in:\n%s", body)
	}
	return header
}
