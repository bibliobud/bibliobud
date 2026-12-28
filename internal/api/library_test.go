package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
)

// isbnSeq makes each test book's ISBN unique.
var isbnSeq atomic.Int64

// insertBook adds a shared book with plain SQL and returns its id.
func insertBook(t *testing.T, db *sql.DB, title string) int64 {
	t.Helper()
	var id int64
	err := db.QueryRowContext(t.Context(),
		`INSERT INTO books (work_id, isbn13, title, authors, publisher, published_year, source, created_at)
		 VALUES ($1, $2, $3, '["Frank Herbert"]', 'Chilton', 1965, 'manual', $4) RETURNING id`,
		dbtest.NewWork(t, db), fmt.Sprintf("978%010d", isbnSeq.Add(1)), title, time.Now().UTC()).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// decode reads a JSON response with the given status into v.
func decode(t *testing.T, resp *http.Response, status int, v any) {
	t.Helper()
	if resp.StatusCode != status {
		body := decodeError(t, resp)
		t.Fatalf("status = %d, want %d; error %+v", resp.StatusCode, status, body.Error)
	}
	if v == nil {
		return
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

func TestLibraryEntry(t *testing.T) {
	srv := newServer(t)
	bid := insertBook(t, srv.db, "Dune")
	path := fmt.Sprintf("%s/library/%d", Prefix, bid)

	// Not in the library yet.
	wantError(t, request(t, srv, "GET", path, srv.token, ""), 404, "not_in_library")

	// PUT adds it: 201 the first time, 200 after.
	var e entryJSON
	decode(t, request(t, srv, "PUT", path, srv.token,
		`{"status": "read", "rating": 4, "started_on": "2024-01-02", "finished_on": "2024-02-01", "notes": "loved it"}`),
		http.StatusCreated, &e)
	if *e.Book.ID != bid || e.Book.Source != "manual" || e.Book.Title != "Dune" || *e.Status != "read" || *e.Rating != 4 ||
		*e.StartedOn != "2024-01-02" || *e.FinishedOn != "2024-02-01" || e.Notes != "loved it" || e.Owned {
		t.Fatalf("entry = %+v", e)
	}

	// Ratings come back exactly as given.
	for _, rating := range []string{"4", "4.5", "3.7"} {
		var raw map[string]json.RawMessage
		decode(t, request(t, srv, "PUT", path, srv.token, `{"rating": `+rating+`}`), http.StatusOK, &raw)
		if string(raw["rating"]) != rating {
			t.Errorf("rating %s came back as %s", rating, raw["rating"])
		}
	}

	// PUT replaces: omitted fields are cleared, except the dates.
	var raw map[string]any
	decode(t, request(t, srv, "PUT", path, srv.token, `{"status": "reading"}`), http.StatusOK, &raw)
	if raw["rating"] != nil {
		t.Errorf("rating = %v after PUT without it, want null", raw["rating"])
	}
	if raw["started_on"] != "2024-01-02" || raw["finished_on"] != "2024-02-01" {
		t.Errorf("dates %v to %v after PUT without them, want them kept", raw["started_on"], raw["finished_on"])
	}
	if raw["status"] != "reading" || raw["notes"] != "" {
		t.Errorf("status %v, notes %q", raw["status"], raw["notes"])
	}

	// Bad bodies.
	wantError(t, request(t, srv, "PUT", path, srv.token, `{"rating": 5.5}`), 422, "invalid_field")
	wantError(t, request(t, srv, "PUT", path, srv.token, `{"rating": 0}`), 422, "invalid_field")
	wantError(t, request(t, srv, "PUT", path, srv.token, `{"status": ""}`), 422, "invalid_field")
	wantError(t, request(t, srv, "PUT", path, srv.token, `{"status": "owned"}`), 422, "invalid_field")
	wantError(t, request(t, srv, "PUT", path, srv.token, `{"started_on": "02/01/2024"}`), 422, "invalid_field")
	wantError(t, request(t, srv, "PUT", path, srv.token, `{"started_on": ""}`), 422, "invalid_field")
	wantError(t, request(t, srv, "PUT", path, srv.token, `{"finished_on": ""}`), 422, "invalid_field")
	wantError(t, request(t, srv, "PUT", path, srv.token, `{"stars": 3}`), 400, "invalid_json")
	wantError(t, request(t, srv, "PUT", path, srv.token, `{} {}`), 400, "invalid_json")
	wantError(t, request(t, srv, "PUT", path, srv.token, `not json`), 400, "invalid_json")
	wantError(t, request(t, srv, "PUT", Prefix+"/library/9999", srv.token, `{}`), 404, "book_not_found")
	big := `{"notes": "` + strings.Repeat("x", maxJSONBody) + `"}`
	wantError(t, request(t, srv, "PUT", path, srv.token, big), 413, "request_too_large")

	// No body is an empty object: it clears everything.
	decode(t, request(t, srv, "PUT", path, srv.token, ""), http.StatusOK, &raw)
	if raw["status"] != nil || raw["notes"] != "" {
		t.Fatalf("PUT without a body = %v", raw)
	}

	// Another user doesn't see it.
	_, other := authtest.Login(t, srv.db)
	wantError(t, request(t, srv, "GET", path, other, ""), 404, "not_in_library")

	// GET shows the entry with its (empty) readings, copies, shelves and tags.
	var d detailJSON
	decode(t, request(t, srv, "GET", path, srv.token, ""), http.StatusOK, &d)
	for _, r := range d.Readings {
		decode(t, request(t, srv, "DELETE", fmt.Sprintf("%s/readings/%d", Prefix, r.ID), srv.token, ""), http.StatusNoContent, nil)
	}
	decode(t, request(t, srv, "GET", path, srv.token, ""), http.StatusOK, &raw)
	for _, k := range []string{"readings", "copies", "shelves", "tags"} {
		if v, ok := raw[k].([]any); !ok || len(v) != 0 {
			t.Errorf("%s = %#v, want []", k, raw[k])
		}
	}

	// DELETE removes it.
	resp := request(t, srv, "DELETE", path, srv.token, "")
	decode(t, resp, http.StatusNoContent, nil)
	wantError(t, request(t, srv, "DELETE", path, srv.token, ""), 404, "not_in_library")
	wantError(t, request(t, srv, "GET", path, srv.token, ""), 404, "not_in_library")
}

func TestCopiesAPI(t *testing.T) {
	srv := newServer(t)
	bid := insertBook(t, srv.db, "Dune")
	copiesPath := fmt.Sprintf("%s/library/%d/copies", Prefix, bid)

	// Adding a copy puts the book in the library, owned.
	var c copyJSON
	decode(t, request(t, srv, "POST", copiesPath, srv.token,
		`{"format": "hardcover", "condition": "good", "signed": true, "acquired_on": "2020-05-01", "notes": "gift"}`),
		http.StatusCreated, &c)
	if c.BookID != bid || c.Format != "hardcover" || c.Condition != "good" || !c.Signed || *c.AcquiredOn != "2020-05-01" || c.Notes != "gift" {
		t.Fatalf("copy = %+v", c)
	}
	var d detailJSON
	decode(t, request(t, srv, "GET", fmt.Sprintf("%s/library/%d", Prefix, bid), srv.token, ""), http.StatusOK, &d)
	if !d.Owned || d.CopyCount != 1 || len(d.Copies) != 1 || d.Copies[0].ID != c.ID {
		t.Fatalf("detail = %+v", d)
	}

	wantError(t, request(t, srv, "POST", copiesPath, srv.token, `{"format": "scroll"}`), 422, "invalid_field")
	wantError(t, request(t, srv, "POST", copiesPath, srv.token, `{"acquired_on": ""}`), 422, "invalid_field")
	wantError(t, request(t, srv, "POST", Prefix+"/library/9999/copies", srv.token, `{}`), 404, "book_not_found")

	// PATCH changes only what's present; null clears acquired_on.
	copyPath := fmt.Sprintf("%s/copies/%d", Prefix, c.ID)
	decode(t, request(t, srv, "PATCH", copyPath, srv.token, `{"signed": false, "acquired_on": null}`), http.StatusOK, &c)
	if c.Signed || c.AcquiredOn != nil || c.Format != "hardcover" || c.Notes != "gift" {
		t.Fatalf("patched copy = %+v", c)
	}
	wantError(t, request(t, srv, "PATCH", copyPath, srv.token, `{"color": "red"}`), 400, "invalid_json")
	wantError(t, request(t, srv, "PATCH", copyPath, srv.token, `{"signed": "yes"}`), 400, "invalid_json")
	wantError(t, request(t, srv, "PATCH", copyPath, srv.token, `{"notes": null}`), 400, "invalid_json")
	wantError(t, request(t, srv, "PATCH", copyPath, srv.token, `{"acquired_on": ""}`), 422, "invalid_field")
	wantError(t, request(t, srv, "PATCH", copyPath, srv.token, `{"condition": "mint"}`), 422, "invalid_field")

	// Another user's copy is not found.
	_, other := authtest.Login(t, srv.db)
	wantError(t, request(t, srv, "PATCH", copyPath, other, `{"notes": "mine"}`), 404, "copy_not_found")
	wantError(t, request(t, srv, "DELETE", copyPath, other, ""), 404, "copy_not_found")

	decode(t, request(t, srv, "DELETE", copyPath, srv.token, ""), http.StatusNoContent, nil)
	wantError(t, request(t, srv, "DELETE", copyPath, srv.token, ""), 404, "copy_not_found")
	// The book stays in the library.
	decode(t, request(t, srv, "GET", fmt.Sprintf("%s/library/%d", Prefix, bid), srv.token, ""), http.StatusOK, &d)
	if d.Owned || len(d.Copies) != 0 {
		t.Fatalf("detail after delete = %+v", d)
	}
}

func TestListLibrary(t *testing.T) {
	srv := newServer(t)
	var ids []int64
	for i := range 5 {
		bid := insertBook(t, srv.db, fmt.Sprintf("Book %d", i))
		ids = append(ids, bid)
		status := `"reading"`
		if i%2 == 1 {
			status = "null"
		}
		decode(t, request(t, srv, "PUT", fmt.Sprintf("%s/library/%d", Prefix, bid), srv.token,
			`{"status": `+status+`}`), http.StatusCreated, nil)
	}

	var got []int64
	next := ""
	for page := 0; ; page++ {
		path := Prefix + "/library?limit=2"
		if next != "" {
			path += "&cursor=" + next
		}
		var l struct {
			Items      []entryJSON `json:"items"`
			NextCursor *string     `json:"next_cursor"`
		}
		decode(t, request(t, srv, "GET", path, srv.token, ""), http.StatusOK, &l)
		for _, e := range l.Items {
			got = append(got, *e.Book.ID)
		}
		if l.NextCursor == nil {
			break
		}
		next = *l.NextCursor
		if page > 5 {
			t.Fatal("too many pages")
		}
	}
	if len(got) != 5 || got[0] != ids[4] || got[4] != ids[0] {
		t.Fatalf("ids = %v, want %v newest first", got, ids)
	}

	var l struct {
		Items      []entryJSON `json:"items"`
		NextCursor *string     `json:"next_cursor"`
	}
	decode(t, request(t, srv, "GET", Prefix+"/library?status=none", srv.token, ""), http.StatusOK, &l)
	if len(l.Items) != 2 || l.NextCursor != nil {
		t.Fatalf("status=none: %d items, next %v", len(l.Items), l.NextCursor)
	}

	// An empty library lists [] with a null cursor.
	_, other := authtest.Login(t, srv.db)
	resp := request(t, srv, "GET", Prefix+"/library", other, "")
	decode(t, resp, http.StatusOK, nil)
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(body)) != `{"items":[],"next_cursor":null}` {
		t.Fatalf("empty list = %s", body)
	}

	for _, tc := range []struct{ query, code string }{
		{"status=owned", "invalid_status"},
		{"status=", "invalid_status"},
		{"limit=0", "invalid_limit"},
		{"limit=201", "invalid_limit"},
		{"limit=ten", "invalid_limit"},
		{"cursor=garbage!", "invalid_cursor"},
	} {
		wantError(t, request(t, srv, "GET", Prefix+"/library?"+tc.query, srv.token, ""), 400, tc.code)
	}
}

func TestLibraryRoutesNeedSignIn(t *testing.T) {
	srv := newServer(t)
	for _, rt := range []struct{ method, path string }{
		{"GET", "/library"},
		{"GET", "/library/1"},
		{"PUT", "/library/1"},
		{"DELETE", "/library/1"},
		{"POST", "/library/1/readings"},
		{"PUT", "/readings/1"},
		{"DELETE", "/readings/1"},
		{"POST", "/library/1/copies"},
		{"PATCH", "/copies/1"},
		{"DELETE", "/copies/1"},
	} {
		wantUnauthorized(t, request(t, srv, rt.method, Prefix+rt.path, "", ""))
	}
}
