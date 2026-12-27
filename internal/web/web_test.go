package web

import (
	"database/sql"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/books/bookstest"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
	"github.com/bibliobud/bibliobud/internal/importer"
	"github.com/bibliobud/bibliobud/internal/importer/goodreads"
	"github.com/bibliobud/bibliobud/internal/importer/hardcover"
	"github.com/bibliobud/bibliobud/internal/library"
)

type testEnv struct {
	web   *Web
	mux   *http.ServeMux
	db    *sql.DB
	ol    *bookstest.OpenLibrary // the fake Open Library the books service uses
	user  auth.User
	token string // user's session token
}

// newTestEnv builds the web UI on a fresh database with signups open and
// one signed-in user.
func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	db := dbtest.Open(t)
	return newTestEnvWith(t, db, authtest.NewService(t, db), true)
}

func newTestEnvWith(t *testing.T, db *sql.DB, svc *auth.Service, withUser bool) *testEnv {
	t.Helper()
	booksSvc, ol := bookstest.NewService(t, db)
	lib := library.New(db)
	s, err := newWeb(slog.New(slog.NewTextHandler(io.Discard, nil)), svc, booksSvc, lib, importer.New(booksSvc, lib, goodreads.Source, hardcover.Source), templateFS, staticFS)
	if err != nil {
		t.Fatal(err)
	}
	e := &testEnv{web: s, mux: http.NewServeMux(), db: db, ol: ol}
	s.Register(e.mux)
	if withUser {
		e.user, e.token = authtest.Login(t, db)
	}
	return e
}

func newTestWeb(t *testing.T) *Web {
	t.Helper()
	return newTestEnv(t).web
}

func newTestMux(t *testing.T) *http.ServeMux {
	t.Helper()
	return newTestEnv(t).mux
}

// cookie is the header map for a request from e's signed-in browser.
func (e *testEnv) cookie() map[string]string {
	return map[string]string{"Cookie": auth.CookieName + "=" + e.token}
}

// useOrdinaryUser makes e's browser a second user's: the first one owns the
// server.
func (e *testEnv) useOrdinaryUser(t *testing.T) {
	t.Helper()
	e.user, e.token = authtest.Login(t, e.db)
}

// hx is e.cookie() plus the HX-Request header of an HTMX request.
func (e *testEnv) hx() map[string]string {
	h := e.cookie()
	h["HX-Request"] = "true"
	return h
}

// insertBook adds a shared book with plain SQL and returns its id.
func (e *testEnv) insertBook(t *testing.T, title string) int64 {
	t.Helper()
	var id int64
	err := e.db.QueryRowContext(t.Context(),
		`INSERT INTO books (work_id, title, authors, publisher, source, created_at)
		 VALUES ($1, $2, '["Frank Herbert"]', 'Chilton', 'manual', $3) RETURNING id`,
		dbtest.NewWork(t, e.db), title, time.Now().UTC()).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func get(t *testing.T, h http.Handler, path string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// post submits form values to path, with optional headers.
func post(t *testing.T, h http.Handler, path string, form url.Values, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}
func wantHTML(t *testing.T, rec *httptest.ResponseRecorder, status int) string {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body:\n%s", rec.Code, status, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want text/html; charset=utf-8", ct)
	}
	return rec.Body.String()
}

func wantContains(t *testing.T, body string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(body, s) {
			t.Errorf("body does not contain %q; body:\n%s", s, body)
		}
	}
}

func wantNotContains(t *testing.T, body string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if strings.Contains(body, s) {
			t.Errorf("body contains %q; body:\n%s", s, body)
		}
	}
}

// TestTemplatesRender parses every template (New fails otherwise) and
// renders every page, both as a full document and as a fragment, so an
// execution error in any page fails here rather than in production.
func TestTemplatesRender(t *testing.T) {
	s := newTestWeb(t)
	errs := fieldErrors{"username": "bad", "email": "bad", "password": "bad", "current_password": "bad"}
	sample := map[string]any{
		"error":    errorData{Status: 404, Title: "Not Found", Message: "m"},
		"login":    loginData{Login: "ada", Next: "/x", Error: "wrong", SignupAllowed: true},
		"signup":   signupData{Username: "ada", Email: "a@b.c", Errors: errs, First: true},
		"settings": settingsData{Errors: errs, PasswordChanged: true},
		"users":    usersData{Username: "ada", Email: "a@b.c", Errors: errs, Added: true},
		"library":  sampleLibrary(),
		"book":     sampleBook(),
		"shelves_tags": collectionsData{Text: kindTexts[library.Shelf], NewName: "x", NewError: "bad",
			Rows: []collectionRow{{Collection: library.Collection{Kind: library.Shelf, ID: 1, Name: "SF", BookCount: 1}, Form: "S", Error: "bad"}}},
		"scan":     scanData{ISBN: "123", Errors: fieldErrors{"isbn": "bad"}, NotFound: true},
		"book_new": newBookData{Form: bookForm{Title: "T", Authors: "A\nB", Source: "openlibrary", From: "scan", OpenLibraryWork: "OL1W"}, Answer: &answer{Heading: "H", Lead: "L", Match: "M"}, Errors: fieldErrors{"": "bad", "title": "bad", "authors": "bad"}},
		"match": matchData{Book: books.Book{ID: 1, Title: "T"}, Q: "q", MayLink: true, Error: "e", More: true,
			Rows: []matchView{{Book: books.Book{ID: 2, Title: "R"}, Detail: "d", Editions: 2, JoinsEntries: true}}},
		"join": joinData{Error: "e", JoinPreview: library.JoinPreview{Both: 1,
			From: books.Work{Editions: []books.Book{{ID: 1, Title: "T"}}}, Into: books.Work{Editions: []books.Book{{ID: 2, Title: "R"}}}}},
		"separate":   separateData{Error: "e", SeparatePreview: library.SeparatePreview{Have: 2, Split: 1, Work: books.Work{Editions: []books.Book{{ID: 1}, {ID: 2}}}}},
		"duplicates": duplicatesData{Joined: true, Rows: []library.Duplicate{{Book: books.Book{ID: 2, Title: "T"}, Other: books.Book{ID: 1, Title: "T"}}}},
		"search": searchData{Q: "q", Local: []library.Found{{Book: books.Book{ID: 1, Title: "T"}, Editions: 2}}, More: true, OpenLibrary: true,
			Remote: []searchResult{newSearchResult(books.Result{ISBN13: "9780140328721", Title: "R", Authors: []string{"A"}, Work: "OL1W", Editions: 2}, "q")}},
		"pick_edition": pickEditionData{Title: "T", Authors: []string{"A"}, Q: "q", More: "/x",
			Rows: []editionRow{newEditionRow(books.Result{Title: "R", Format: "paperback"}, "T", nil)}},
	}
	if len(s.pages) == 0 {
		t.Fatal("no pages parsed")
	}
	user := &auth.User{ID: 1, Username: "ada", IsOwner: true}
	for name := range s.pages {
		for _, block := range []string{"layout", "fragment"} {
			if _, err := s.execute(view{Path: "/", User: user, Data: sample[name]}, name, block); err != nil {
				t.Errorf("page %s, block %s: %v", name, block, err)
			}
			if name == "settings" {
				continue // signed-in only
			}
			if _, err := s.execute(view{Path: "/", Data: sample[name]}, name, block); err != nil {
				t.Errorf("page %s, block %s, signed out: %v", name, block, err)
			}
		}
	}
}

func TestLibraryFullPage(t *testing.T) {
	e := newTestEnv(t)
	rec := get(t, e.mux, "/library", e.cookie())
	body := wantHTML(t, rec, http.StatusOK)
	wantContains(t, body,
		"<!DOCTYPE html>",
		"<title>Library · BiblioBud</title>",
		`<main id="main"`,
		`<nav class="site-nav"`,
		`<a href="/library" aria-current="page">Library</a>`,
		`href="/static/app.css?v=`,
		`src="/static/htmx.min.js?v=`,
		`src="/static/feedback.js?v=`, `id="announce-done" role="status"`, `id="announce-problem" role="alert"`,
		"Your library",
		`<meta name="htmx-config" content='{"historyCacheSize":0,`,
		"Logged in as <strong>"+e.user.Username+"</strong>",
		`<form method="post" action="/logout">`,
		`<a href="/settings">Settings</a>`,
	)
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if v := rec.Header().Get("Vary"); !strings.Contains(v, "HX-Request") {
		t.Errorf("Vary = %q, want it to include HX-Request", v)
	}
}

func TestLibraryHTMXFragment(t *testing.T) {
	e := newTestEnv(t)
	hx := e.cookie()
	hx["HX-Request"] = "true"

	rec := get(t, e.mux, "/library", hx)
	body := wantHTML(t, rec, http.StatusOK)
	wantContains(t, body, "Your library", "<title>Library · BiblioBud</title>")
	wantNotContains(t, body, "<!DOCTYPE", "<html", "<head>", "<body", "<main", "site-header")

	// Boosted links and history restores swap the whole body, so they
	// need the full document.
	for _, h := range []string{"HX-Boosted", "HX-History-Restore-Request"} {
		hdr := e.cookie()
		hdr["HX-Request"] = "true"
		hdr[h] = "true"
		rec := get(t, e.mux, "/library", hdr)
		body := wantHTML(t, rec, http.StatusOK)
		wantContains(t, body, "<!DOCTYPE html>", `<main id="main"`)
	}
}

func TestNotFound(t *testing.T) {
	mux := newTestMux(t)
	for _, path := range []string{"/nope", "/nope/123", "/static/", "/static/nope.css"} {
		t.Run(path, func(t *testing.T) {
			body := wantHTML(t, get(t, mux, path, nil), http.StatusNotFound)
			wantContains(t, body, "<!DOCTYPE html>", "<h1>Not Found</h1>", `<main id="main"`)
			wantNotContains(t, body, `aria-current`)
		})
	}

	// Non-GET methods on unknown paths get the same page.
	req := httptest.NewRequest(http.MethodPost, "/nope", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	wantHTML(t, rec, http.StatusNotFound)
}

func TestDenyCrossOrigin(t *testing.T) {
	e := newTestEnv(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	authtest.AddCookie(req, e.token)
	e.web.DenyCrossOrigin(rec, req)
	body := wantHTML(t, rec, http.StatusForbidden)
	// The nav still shows who is signed in.
	wantContains(t, body, "<h1>Forbidden</h1>", "Logged in as <strong>"+e.user.Username)
}

func TestStatic(t *testing.T) {
	s := newTestWeb(t)
	mux := http.NewServeMux()
	s.Register(mux)

	tests := []struct {
		name, ctype string
	}{
		{"app.css", "text/css; charset=utf-8"},
		{"htmx.min.js", "text/javascript; charset=utf-8"},
		{"favicon.svg", "image/svg+xml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, err := s.static.url(tt.name)
			if err != nil {
				t.Fatal(err)
			}

			rec := get(t, mux, url, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); ct != tt.ctype {
				t.Errorf("Content-Type = %q, want %q", ct, tt.ctype)
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
				t.Errorf("versioned Cache-Control = %q", cc)
			}
			want, _ := fs.ReadFile(staticFS, "static/"+tt.name)
			if rec.Body.String() != string(want) {
				t.Error("body differs from the embedded file")
			}

			// Unversioned or stale URLs must revalidate.
			for _, u := range []string{"/static/" + tt.name, "/static/" + tt.name + "?v=old"} {
				if cc := get(t, mux, u, nil).Header().Get("Cache-Control"); cc != "no-cache" {
					t.Errorf("%s: Cache-Control = %q, want no-cache", u, cc)
				}
			}

			etag := rec.Header().Get("ETag")
			if etag == "" {
				t.Fatal("no ETag")
			}
			if c := get(t, mux, "/static/"+tt.name, map[string]string{"If-None-Match": etag}).Code; c != http.StatusNotModified {
				t.Errorf("If-None-Match: status = %d, want 304", c)
			}
		})
	}
}

// TestRenderErrorIsClean renders a page whose template fails halfway and
// checks that the response is the 500 page, with none of the partial
// output.
func TestRenderErrorIsClean(t *testing.T) {
	layout, err := fs.ReadFile(templateFS, "templates/layout.html")
	if err != nil {
		t.Fatal(err)
	}
	errPage, err := fs.ReadFile(templateFS, "templates/pages/error.html")
	if err != nil {
		t.Fatal(err)
	}
	tmpl := fstest.MapFS{
		"templates/layout.html":      {Data: layout},
		"templates/pages/error.html": {Data: errPage},
		"templates/pages/broken.html": {Data: []byte(
			`{{define "title"}}Broken{{end}}{{define "content"}}<p>PARTIAL OUTPUT</p>{{.Data.Missing}}{{end}}`,
		)},
	}
	s, err := newWeb(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil, nil, nil, tmpl, staticFS)
	if err != nil {
		t.Fatal(err)
	}

	for _, hx := range []string{"", "true"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/broken", nil)
		if hx != "" {
			req.Header.Set("HX-Request", hx)
		}
		s.render(rec, req, http.StatusOK, "broken", struct{}{})
		body := wantHTML(t, rec, http.StatusInternalServerError)
		wantContains(t, body, "<h1>Internal Server Error</h1>")
		wantNotContains(t, body, "PARTIAL OUTPUT", "Missing")
	}
}

func TestParseTemplatesRequiresBlocks(t *testing.T) {
	tmpl := fstest.MapFS{
		"templates/layout.html":     {Data: []byte(`{{define "layout"}}{{template "content" .}}{{end}}`)},
		"templates/pages/half.html": {Data: []byte(`{{define "content"}}x{{end}}`)},
	}
	if _, err := parseTemplates(tmpl, "templates", nil); err == nil || !strings.Contains(err.Error(), `"title"`) {
		t.Fatalf("err = %v, want a missing \"title\" error", err)
	}
}

func TestNavLink(t *testing.T) {
	tests := []struct {
		path, href string
		want       bool
	}{
		{"/", "/", true},
		{"/library", "/", false},
		{"/library", "/library", true},
		{"/library/12", "/library", true},
		{"/libraryx", "/library", false},
	}
	for _, tt := range tests {
		if got := newNavLink(tt.path, tt.href, "x", "").Current; got != tt.want {
			t.Errorf("newNavLink(%q, %q).Current = %v, want %v", tt.path, tt.href, got, tt.want)
		}
	}
}
