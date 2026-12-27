package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/books/bookstest"
)

// decodeJSON decodes a JSON response body into a generic value.
func decodeJSON(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	return v
}

func wantError(t *testing.T, resp *http.Response, status int, code string) {
	t.Helper()
	body := decodeError(t, resp)
	if resp.StatusCode != status || body.Error.Code != code {
		t.Fatalf("status %d, code %q (%s); want %d %s", resp.StatusCode, body.Error.Code, body.Error.Message, status, code)
	}
}

func TestBookRoutesNeedUser(t *testing.T) {
	srv := newServer(t)
	for _, rt := range []struct{ method, path, body string }{
		{"GET", "/books/isbn/9780140328721", ""},
		{"GET", "/books/search?q=dune", ""},
		{"POST", "/books", `{"title": "x"}`},
	} {
		wantUnauthorized(t, request(t, srv, rt.method, Prefix+rt.path, "", rt.body))
	}
}

func TestLookupISBN(t *testing.T) {
	srv := newServer(t)
	srv.ol.AddEdition("9780140328721", bookstest.Edition{
		Title: "Fantastic Mr. Fox", Authors: []string{"Roald Dahl"}, Publisher: "Puffin",
		PublishDate: "October 1, 1988", Pages: 96, CoverID: 1,
	})

	resp := request(t, srv, "GET", Prefix+"/books/isbn/0-14-032872-6", srv.token, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	b := decodeJSON(t, resp)
	want := map[string]any{
		"isbn13": "9780140328721", "title": "Fantastic Mr. Fox", "publisher": "Puffin",
		"published_year": 1988.0, "page_count": 96.0, "source": "openlibrary",
		"cover_url": "https://covers.openlibrary.org/b/id/1-M.jpg",
	}
	for k, v := range want {
		if b[k] != v {
			t.Errorf("%s = %v, want %v", k, b[k], v)
		}
	}
	if b["id"] == nil || b["created_at"] == nil {
		t.Errorf("id or created_at missing: %v", b)
	}
	if a, _ := b["authors"].([]any); len(a) != 1 || a[0] != "Roald Dahl" {
		t.Errorf("authors = %v", b["authors"])
	}

	// Cached: served while Open Library is down.
	srv.ol.FailWith(http.StatusInternalServerError)
	if resp := request(t, srv, "GET", Prefix+"/books/isbn/9780140328721", srv.token, ""); resp.StatusCode != 200 {
		t.Errorf("cached lookup status = %d", resp.StatusCode)
	}
	wantError(t, request(t, srv, "GET", Prefix+"/books/isbn/9780306406157", srv.token, ""), 502, "upstream_unavailable")
	srv.ol.FailWith(0)
	wantError(t, request(t, srv, "GET", Prefix+"/books/isbn/9780306406157", srv.token, ""), 404, "not_found")
	wantError(t, request(t, srv, "GET", Prefix+"/books/isbn/123", srv.token, ""), 400, "invalid_isbn")
}

func TestCreateBook(t *testing.T) {
	srv := newServer(t)

	resp := request(t, srv, "POST", Prefix+"/books", srv.token,
		`{"isbn": "978-0-306-40615-7", "title": "Notes", "authors": ["A. Writer"], "published_year": 2001, "page_count": 120}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	b := decodeJSON(t, resp)
	if b["isbn13"] != "9780306406157" || b["source"] != "manual" || b["published_year"] != 2001.0 || b["publisher"] != "" {
		t.Errorf("created = %v", b)
	}

	// Exactly isbn, title and authors: 201 with a JSON body.
	resp = request(t, srv, "POST", Prefix+"/books", srv.token,
		`{"isbn": "9780140328721", "title": "Fantastic Mr. Fox", "authors": ["Roald Dahl"]}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("isbn/title/authors: status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	b = decodeJSON(t, resp)
	if a, _ := b["authors"].([]any); b["isbn13"] != "9780140328721" || b["title"] != "Fantastic Mr. Fox" ||
		len(a) != 1 || a[0] != "Roald Dahl" || b["id"] == nil || b["page_count"] != nil {
		t.Errorf("isbn/title/authors: created = %v", b)
	}

	// Minimal: nulls for everything unknown.
	resp = request(t, srv, "POST", Prefix+"/books", srv.token, `{"title": "Bare"}`)
	b = decodeJSON(t, resp)
	if resp.StatusCode != 201 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	for _, k := range []string{"isbn13", "published_year", "page_count"} {
		if v, ok := b[k]; !ok || v != nil {
			t.Errorf("%s = %v (present %v), want null", k, v, ok)
		}
	}
	if a, ok := b["authors"].([]any); !ok || len(a) != 0 {
		t.Errorf("authors = %v, want []", b["authors"])
	}

	wantError(t, request(t, srv, "POST", Prefix+"/books", srv.token, `{"isbn": "9780306406157", "title": "Again"}`), 409, "book_exists")
	for _, body := range []string{"nope", `{"title": "x", "cover_url": "x"}`, `{"title": 5}`, `{"title": "x"} {}`, `[]`} {
		wantError(t, request(t, srv, "POST", Prefix+"/books", srv.token, body), 400, "invalid_json")
	}
	big := `{"title": "` + strings.Repeat("t", maxJSONBody) + `"}`
	wantError(t, request(t, srv, "POST", Prefix+"/books", srv.token, big), 413, "request_too_large")
	for _, body := range []string{
		"", `{"title": ""}`, `{"title": "x", "isbn": "123"}`, `{"title": "x", "published_year": 0}`,
		`{"title": "x", "page_count": 0}`, `{"title": "x", "page_count": -3}`,
		`{"title": "` + strings.Repeat("t", 501) + `"}`,
	} {
		wantError(t, request(t, srv, "POST", Prefix+"/books", srv.token, body), 422, "invalid_field")
	}
}

func TestSearchBooks(t *testing.T) {
	srv := newServer(t)
	for _, body := range []string{
		`{"title": "Dune", "authors": ["Frank Herbert"]}`,
		`{"title": "Dune Messiah", "authors": ["Frank Herbert"]}`,
		`{"title": "Emma", "authors": ["Jane Austen"]}`,
	} {
		if resp := request(t, srv, "POST", Prefix+"/books", srv.token, body); resp.StatusCode != 201 {
			t.Fatalf("seed: status %d", resp.StatusCode)
		}
	}

	resp := request(t, srv, "GET", Prefix+"/books/search?q=herbert", srv.token, "")
	got := decodeJSON(t, resp)
	items, _ := got["items"].([]any)
	if resp.StatusCode != 200 || len(items) != 2 || got["next_cursor"] != nil {
		t.Fatalf("status %d, body %v", resp.StatusCode, got)
	}
	if first, _ := items[0].(map[string]any); first["title"] != "Dune" {
		t.Errorf("first = %v", items[0])
	}

	resp = request(t, srv, "GET", Prefix+"/books/search?q=herbert&limit=1", srv.token, "")
	if items, _ := decodeJSON(t, resp)["items"].([]any); len(items) != 1 {
		t.Errorf("limit=1 gave %d items", len(items))
	}
	resp = request(t, srv, "GET", Prefix+"/books/search?q=zzz", srv.token, "")
	if string(mustRead(t, resp)) != `{"items":[],"next_cursor":null}`+"\n" {
		t.Error("empty search is not an empty list")
	}

	srv.ol.SetSearch(bookstest.SearchDoc{Title: "Dune", Authors: []string{"Frank Herbert"}, ISBNs: []string{"9780441013593"}, PublishDate: "2005"})
	resp = request(t, srv, "GET", Prefix+"/books/search?q=dune&source=openlibrary", srv.token, "")
	got = decodeJSON(t, resp)
	items, _ = got["items"].([]any)
	if resp.StatusCode != 200 || len(items) != 1 {
		t.Fatalf("openlibrary: status %d, body %v", resp.StatusCode, got)
	}
	r, _ := items[0].(map[string]any)
	if v, ok := r["id"]; !ok || v != nil || r["isbn13"] != "9780441013593" || r["source"] != "openlibrary" || r["published_year"] != 2005.0 {
		t.Errorf("openlibrary result = %v", r)
	}

	srv.ol.FailWith(http.StatusServiceUnavailable)
	wantError(t, request(t, srv, "GET", Prefix+"/books/search?q=dune&source=openlibrary", srv.token, ""), 503, "upstream_busy")
	wantError(t, request(t, srv, "GET", Prefix+"/books/isbn/9780306406157", srv.token, ""), 503, "upstream_busy")
	srv.ol.FailWith(http.StatusBadGateway)
	wantError(t, request(t, srv, "GET", Prefix+"/books/search?q=dune&source=openlibrary", srv.token, ""), 502, "upstream_unavailable")
	wantError(t, request(t, srv, "GET", Prefix+"/books/search?q=dune&source=amazon", srv.token, ""), 400, "invalid_source")
	for _, l := range []string{"0", "51", "x", "-1"} {
		wantError(t, request(t, srv, "GET", Prefix+"/books/search?q=dune&limit="+l, srv.token, ""), 400, "invalid_limit")
	}
}

func mustRead(t *testing.T, resp *http.Response) []byte {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
