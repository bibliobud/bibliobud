package web

import (
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func newTestWeb(t *testing.T) *Web {
	t.Helper()
	s, err := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newTestMux(t *testing.T) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	newTestWeb(t).Register(mux)
	return mux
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
	sample := map[string]any{
		"error": errorData{Status: 404, Title: "Not Found", Message: "m"},
	}
	if len(s.pages) == 0 {
		t.Fatal("no pages parsed")
	}
	for name := range s.pages {
		for _, block := range []string{"layout", "fragment"} {
			if _, err := s.execute("/", name, block, sample[name]); err != nil {
				t.Errorf("page %s, block %s: %v", name, block, err)
			}
		}
	}
}

func TestHomeFullPage(t *testing.T) {
	rec := get(t, newTestMux(t), "/", nil)
	body := wantHTML(t, rec, http.StatusOK)
	wantContains(t, body,
		"<!DOCTYPE html>",
		"<title>Home · BiblioBud</title>",
		`<main id="main"`,
		`<nav class="site-nav"`,
		`<a href="/" aria-current="page">Home</a>`,
		`href="/static/app.css?v=`,
		`src="/static/htmx.min.js?v=`,
		"Welcome to BiblioBud",
	)
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache, private" {
		t.Errorf("Cache-Control = %q, want no-cache, private", cc)
	}
	if v := rec.Header().Get("Vary"); !strings.Contains(v, "HX-Request") {
		t.Errorf("Vary = %q, want it to include HX-Request", v)
	}
}

func TestHomeHTMXFragment(t *testing.T) {
	mux := newTestMux(t)

	rec := get(t, mux, "/", map[string]string{"HX-Request": "true"})
	body := wantHTML(t, rec, http.StatusOK)
	wantContains(t, body, "Welcome to BiblioBud", "<title>Home · BiblioBud</title>")
	wantNotContains(t, body, "<!DOCTYPE", "<html", "<head>", "<body", "<main", "site-header")

	// Boosted links and history restores swap the whole body, so they
	// need the full document.
	for _, h := range []string{"HX-Boosted", "HX-History-Restore-Request"} {
		rec := get(t, mux, "/", map[string]string{"HX-Request": "true", h: "true"})
		body := wantHTML(t, rec, http.StatusOK)
		wantContains(t, body, "<!DOCTYPE html>", `<main id="main"`)
	}
}

func TestNotFound(t *testing.T) {
	mux := newTestMux(t)
	for _, path := range []string{"/nope", "/books/123", "/static/", "/static/nope.css"} {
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
	s := newTestWeb(t)
	rec := httptest.NewRecorder()
	s.DenyCrossOrigin(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	body := wantHTML(t, rec, http.StatusForbidden)
	wantContains(t, body, "<h1>Forbidden</h1>")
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
	s, err := newWeb(slog.New(slog.NewTextHandler(io.Discard, nil)), tmpl, staticFS)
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
		if got := newNavLink(tt.path, tt.href, "x").Current; got != tt.want {
			t.Errorf("newNavLink(%q, %q).Current = %v, want %v", tt.path, tt.href, got, tt.want)
		}
	}
}
