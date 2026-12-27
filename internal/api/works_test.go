package api

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
)

// Example:
//
//	GET /api/v1/books/matches/2
//	200 {"items":[{"work_id":1001,"editions":[{"id":1,"work_id":1001,...}]}],"next_cursor":null}
//
//	PUT /api/v1/books/2/work   {"work_id": 1001}
//	200 {"work_id":1001,"editions":[{"id":1,...},{"id":2,...}]}
//
//	PUT /api/v1/library/2/edition
//	200 {"book":{"id":2,"work_id":1001,...},"status":"read",...}
//
//	PATCH /api/v1/copies/1   {"book_id": 2}
//	200 {"id":1,"book_id":2,...}
//
//	POST /api/v1/works/1003/join   {"into": 1001}
//	200 {"work_id":1001,"editions":[...]}
func TestWorksAPI(t *testing.T) {
	srv := newServer(t) // srv.token belongs to the owner
	_, ordinary := authtest.Login(t, srv.db)
	call := func(token, method, path, body string, v any) {
		t.Helper()
		decode(t, request(t, srv, method, Prefix+path, token, body), http.StatusOK, v)
	}
	hard, paper, other := insertBook(t, srv.db, "Dune"), insertBook(t, srv.db, "Dune: A Novel"), insertBook(t, srv.db, "Emma")
	bookPath := func(id int64, rest string) string { return fmt.Sprintf("/books/%d/%s", id, rest) }

	var found struct {
		Items      []workJSON `json:"items"`
		NextCursor *string    `json:"next_cursor"`
	}
	call(ordinary, "GET", fmt.Sprintf("/books/matches/%d", paper), "", &found)
	if len(found.Items) != 1 || found.NextCursor != nil || len(found.Items[0].Editions) != 1 || *found.Items[0].Editions[0].ID != hard {
		t.Fatalf("matches = %+v", found)
	}
	target := found.Items[0].WorkID
	if target != *found.Items[0].Editions[0].WorkID {
		t.Errorf("work_id %d, but its edition says %d", target, *found.Items[0].Editions[0].WorkID)
	}

	// Anyone can group a book nobody else has.
	var w workJSON
	call(ordinary, "PUT", bookPath(paper, "work"), fmt.Sprintf(`{"work_id": %d}`, target), &w)
	if w.WorkID != target || len(w.Editions) != 2 {
		t.Errorf("after grouping: %+v", w)
	}
	wantError(t, request(t, srv, "PUT", Prefix+bookPath(paper, "work"), ordinary, `{"work_id": null}`), http.StatusForbidden, "owner_only")

	// One entry, whichever edition the path names.
	decode(t, request(t, srv, "PUT", fmt.Sprintf("%s/library/%d", Prefix, hard), ordinary, `{"status": "read"}`), http.StatusCreated, nil)
	var c copyJSON
	decode(t, request(t, srv, "POST", fmt.Sprintf("%s/library/%d/copies", Prefix, hard), ordinary, `{}`), http.StatusCreated, &c)
	var d detailJSON
	call(ordinary, "GET", fmt.Sprintf("/library/%d", paper), "", &d)
	if *d.Book.ID != hard || len(d.Editions) != 2 || *d.Status != "read" {
		t.Errorf("entry = %+v", d)
	}
	var e entryJSON
	call(ordinary, "PUT", fmt.Sprintf("/library/%d/edition", paper), "", &e)
	if *e.Book.ID != paper || *e.Status != "read" {
		t.Errorf("after showing the paperback: %+v", e)
	}
	copyPath := fmt.Sprintf("/copies/%d", c.ID)
	call(ordinary, "PATCH", copyPath, fmt.Sprintf(`{"book_id": %d}`, paper), &c)
	if c.BookID != paper {
		t.Errorf("copy = %+v", c)
	}

	// The owner splits and joins.
	call(srv.token, "PUT", bookPath(paper, "work"), `{"work_id": null}`, &w)
	if w.WorkID == target || len(w.Editions) != 1 {
		t.Errorf("after splitting: %+v", w)
	}
	joinPath := fmt.Sprintf("/works/%d/join", w.WorkID)
	into := fmt.Sprintf(`{"into": %d}`, target)
	wantError(t, request(t, srv, "POST", Prefix+joinPath, ordinary, into), http.StatusForbidden, "owner_only")
	call(srv.token, "POST", joinPath, into, &w)
	if w.WorkID != target || len(w.Editions) != 2 {
		t.Errorf("after joining: %+v", w)
	}

	for _, tt := range []struct {
		method, path, body string
		status             int
		code               string
	}{
		{"GET", "/books/matches/999", "", 404, "book_not_found"},
		{"PUT", "/books/999/work", `{"work_id": null}`, 404, "book_not_found"},
		{"PUT", bookPath(other, "work"), `{"work_id": 99999}`, 404, "work_not_found"},
		{"PUT", bookPath(other, "work"), `{}`, 422, "invalid_field"},
		{"PUT", bookPath(other, "work"), `{"work_id": 0}`, 422, "invalid_field"},
		{"PUT", bookPath(other, "work"), `{"work_id": "1"}`, 422, "invalid_field"},
		{"POST", joinPath, into, 404, "work_not_found"}, // it was joined already
		{"POST", fmt.Sprintf("/works/%d/join", target), into, 422, "invalid_field"},
		{"POST", fmt.Sprintf("/works/%d/join", target), `{}`, 422, "invalid_field"},
		{"PUT", fmt.Sprintf("/library/%d/edition", other), "", 404, "not_in_library"},
	} {
		wantError(t, request(t, srv, tt.method, Prefix+tt.path, srv.token, tt.body), tt.status, tt.code)
	}
	wantError(t, request(t, srv, "PATCH", Prefix+copyPath, ordinary, fmt.Sprintf(`{"book_id": %d}`, other)), 422, "invalid_field")
	wantError(t, request(t, srv, "PATCH", Prefix+copyPath, ordinary, `{"book_id": null}`), 400, "invalid_json")
}

func TestWorkRoutesNeedSignIn(t *testing.T) {
	srv := newServer(t)
	for _, r := range [][2]string{
		{"GET", "/books/matches/1"}, {"PUT", "/books/1/work"}, {"POST", "/works/1/join"}, {"PUT", "/library/1/edition"},
	} {
		wantUnauthorized(t, request(t, srv, r[0], Prefix+r[1], "", ""))
	}
}
