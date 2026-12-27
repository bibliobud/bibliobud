package api

import (
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
)

func TestShelvesAPI(t *testing.T) {
	srv := newServer(t)
	bid := insertBook(t, srv.db, "Dune")

	var l struct {
		Items      []collectionJSON `json:"items"`
		NextCursor *string          `json:"next_cursor"`
	}
	decode(t, request(t, srv, "GET", Prefix+"/shelves", srv.token, ""), http.StatusOK, &l)
	if l.Items == nil || len(l.Items) != 0 || l.NextCursor != nil {
		t.Fatalf("empty list = %+v", l)
	}

	var sh collectionJSON
	decode(t, request(t, srv, "POST", Prefix+"/shelves", srv.token, `{"name": " Favourites "}`), http.StatusCreated, &sh)
	if sh.ID == 0 || sh.Name != "Favourites" || *sh.Position != 0 || sh.BookCount != 0 {
		t.Fatalf("created = %+v", sh)
	}
	wantError(t, request(t, srv, "POST", Prefix+"/shelves", srv.token, `{"name": "favourites"}`), 409, "shelf_exists")
	wantError(t, request(t, srv, "POST", Prefix+"/shelves", srv.token, `{}`), 422, "invalid_field")
	wantError(t, request(t, srv, "POST", Prefix+"/shelves", srv.token, `{"name": "x", "position": -1}`), 422, "invalid_field")
	wantError(t, request(t, srv, "POST", Prefix+"/shelves", srv.token, `{"name": "x", "colour": "red"}`), 400, "invalid_json")

	path := fmt.Sprintf("%s/shelves/%d", Prefix, sh.ID)
	bookPath := fmt.Sprintf("%s/books/%d", path, bid)

	// PUT anchors the entry, and is idempotent.
	for range 2 {
		decode(t, request(t, srv, "PUT", bookPath, srv.token, ""), http.StatusNoContent, nil)
	}
	var d detailJSON
	decode(t, request(t, srv, "GET", fmt.Sprintf("%s/library/%d", Prefix, bid), srv.token, ""), http.StatusOK, &d)
	if len(d.Shelves) != 1 || d.Shelves[0].ID != sh.ID || d.Shelves[0].Name != "Favourites" {
		t.Fatalf("entry shelves = %+v", d.Shelves)
	}
	wantError(t, request(t, srv, "PUT", fmt.Sprintf("%s/books/9999", path), srv.token, ""), 404, "book_not_found")
	wantError(t, request(t, srv, "PUT", fmt.Sprintf("%s/shelves/9999/books/%d", Prefix, bid), srv.token, ""), 404, "shelf_not_found")

	// PATCH changes the fields present.
	decode(t, request(t, srv, "PATCH", path, srv.token, `{"position": 4}`), http.StatusOK, &sh)
	if sh.Name != "Favourites" || *sh.Position != 4 || sh.BookCount != 1 {
		t.Fatalf("patched = %+v", sh)
	}
	decode(t, request(t, srv, "PATCH", path, srv.token, `{"name": "Best"}`), http.StatusOK, &sh)
	if sh.Name != "Best" || *sh.Position != 4 {
		t.Fatalf("renamed = %+v", sh)
	}
	wantError(t, request(t, srv, "PATCH", path, srv.token, `{"name": null}`), 400, "invalid_json")
	wantError(t, request(t, srv, "PATCH", path, srv.token, `{"position": "1"}`), 400, "invalid_json")
	wantError(t, request(t, srv, "PATCH", path, srv.token, `{"book_count": 1}`), 400, "invalid_json")
	var other collectionJSON
	decode(t, request(t, srv, "POST", Prefix+"/shelves", srv.token, `{"name": "Other", "position": 1}`), http.StatusCreated, &other)
	wantError(t, request(t, srv, "PATCH", path, srv.token, `{"name": "OTHER"}`), 409, "shelf_exists")

	decode(t, request(t, srv, "GET", Prefix+"/shelves", srv.token, ""), http.StatusOK, &l)
	if len(l.Items) != 2 || l.Items[0].Name != "Other" || l.Items[1].Name != "Best" {
		t.Fatalf("list = %+v", l.Items)
	}

	// Another user sees none of it.
	_, token := authtest.Login(t, srv.db)
	wantError(t, request(t, srv, "PATCH", path, token, `{"name": "Mine"}`), 404, "shelf_not_found")
	wantError(t, request(t, srv, "DELETE", path, token, ""), 404, "shelf_not_found")
	wantError(t, request(t, srv, "DELETE", bookPath, token, ""), 404, "shelf_not_found")
	wantError(t, request(t, srv, "GET", fmt.Sprintf("%s/library?shelf=%d", Prefix, sh.ID), token, ""), 404, "shelf_not_found")

	// DELETE of the link is idempotent; the book stays in the library.
	for range 2 {
		decode(t, request(t, srv, "DELETE", bookPath, srv.token, ""), http.StatusNoContent, nil)
	}
	decode(t, request(t, srv, "GET", fmt.Sprintf("%s/library/%d", Prefix, bid), srv.token, ""), http.StatusOK, &d)
	if len(d.Shelves) != 0 {
		t.Fatalf("entry shelves after removal = %+v", d.Shelves)
	}

	decode(t, request(t, srv, "DELETE", path, srv.token, ""), http.StatusNoContent, nil)
	wantError(t, request(t, srv, "DELETE", path, srv.token, ""), 404, "shelf_not_found")
}

func TestTagsAPI(t *testing.T) {
	srv := newServer(t)
	bid := insertBook(t, srv.db, "Dune")

	var tag collectionJSON
	decode(t, request(t, srv, "POST", Prefix+"/tags", srv.token, `{"name": "re-read"}`), http.StatusCreated, &tag)
	if tag.ID == 0 || tag.Name != "re-read" {
		t.Fatalf("created = %+v", tag)
	}
	wantError(t, request(t, srv, "POST", Prefix+"/tags", srv.token, `{"name": "RE-READ"}`), 409, "tag_exists")
	wantError(t, request(t, srv, "POST", Prefix+"/tags", srv.token, `{"name": "a\nb"}`), 422, "invalid_field")

	linkPath := fmt.Sprintf("%s/library/%d/tags/%d", Prefix, bid, tag.ID)
	for range 2 {
		decode(t, request(t, srv, "PUT", linkPath, srv.token, ""), http.StatusNoContent, nil)
	}
	var l struct {
		Items []collectionJSON `json:"items"`
	}
	decode(t, request(t, srv, "GET", Prefix+"/tags", srv.token, ""), http.StatusOK, &l)
	if len(l.Items) != 1 || l.Items[0].BookCount != 1 {
		t.Fatalf("list = %+v", l.Items)
	}
	wantError(t, request(t, srv, "PUT", fmt.Sprintf("%s/library/9999/tags/%d", Prefix, tag.ID), srv.token, ""), 404, "book_not_found")
	wantError(t, request(t, srv, "PUT", fmt.Sprintf("%s/library/%d/tags/9999", Prefix, bid), srv.token, ""), 404, "tag_not_found")

	path := fmt.Sprintf("%s/tags/%d", Prefix, tag.ID)
	decode(t, request(t, srv, "PATCH", path, srv.token, `{"name": "Re-Read"}`), http.StatusOK, &tag)
	if tag.Name != "Re-Read" || tag.BookCount != 1 {
		t.Fatalf("renamed = %+v", tag)
	}
	wantError(t, request(t, srv, "PATCH", path, srv.token, `{}`), 422, "invalid_field")
	wantError(t, request(t, srv, "PATCH", path, srv.token, `{"name": null}`), 400, "invalid_json")
	wantError(t, request(t, srv, "PATCH", path, srv.token, `{"name": 5}`), 400, "invalid_json")

	for range 2 {
		decode(t, request(t, srv, "DELETE", linkPath, srv.token, ""), http.StatusNoContent, nil)
	}
	decode(t, request(t, srv, "DELETE", path, srv.token, ""), http.StatusNoContent, nil)
	wantError(t, request(t, srv, "DELETE", linkPath, srv.token, ""), 404, "tag_not_found")
}

func TestListLibraryShelfTag(t *testing.T) {
	srv := newServer(t)
	var sh collectionJSON
	var tag collectionJSON
	decode(t, request(t, srv, "POST", Prefix+"/shelves", srv.token, `{"name": "SF"}`), http.StatusCreated, &sh)
	decode(t, request(t, srv, "POST", Prefix+"/tags", srv.token, `{"name": "fav"}`), http.StatusCreated, &tag)
	var ids []int64
	for i := range 4 {
		bid := insertBook(t, srv.db, fmt.Sprintf("Book %d", i))
		ids = append(ids, bid)
		status := `"read"`
		if i == 0 {
			status = "null"
		}
		decode(t, request(t, srv, "PUT", fmt.Sprintf("%s/library/%d", Prefix, bid), srv.token, `{"status": `+status+`}`), http.StatusCreated, nil)
		if i < 3 {
			decode(t, request(t, srv, "PUT", fmt.Sprintf("%s/shelves/%d/books/%d", Prefix, sh.ID, bid), srv.token, ""), http.StatusNoContent, nil)
		}
		if i > 0 {
			decode(t, request(t, srv, "PUT", fmt.Sprintf("%s/library/%d/tags/%d", Prefix, bid, tag.ID), srv.token, ""), http.StatusNoContent, nil)
		}
	}

	list := func(query string) []int64 {
		t.Helper()
		var got []int64
		next := ""
		for {
			path := Prefix + "/library?limit=1&" + query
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
				return got
			}
			next = *l.NextCursor
		}
	}
	for _, tc := range []struct {
		query string
		want  []int64
	}{
		{fmt.Sprintf("shelf=%d", sh.ID), []int64{ids[2], ids[1], ids[0]}},
		{fmt.Sprintf("tag=%d", tag.ID), []int64{ids[3], ids[2], ids[1]}},
		{fmt.Sprintf("shelf=%d&tag=%d", sh.ID, tag.ID), []int64{ids[2], ids[1]}},
		{fmt.Sprintf("shelf=%d&status=none", sh.ID), []int64{ids[0]}},
	} {
		if got := list(tc.query); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.query, got, tc.want)
		}
	}

	for _, tc := range []struct{ query, code string }{
		{"shelf=", "invalid_shelf"},
		{"shelf=abc", "invalid_shelf"},
		{"shelf=0", "invalid_shelf"},
		{"shelf=01", "invalid_shelf"},
		{"tag=-1", "invalid_tag"},
	} {
		wantError(t, request(t, srv, "GET", Prefix+"/library?"+tc.query, srv.token, ""), 400, tc.code)
	}
	wantError(t, request(t, srv, "GET", Prefix+"/library?shelf=9999", srv.token, ""), 404, "shelf_not_found")
	wantError(t, request(t, srv, "GET", Prefix+"/library?tag=9999", srv.token, ""), 404, "tag_not_found")
}

func TestShelfTagRoutesNeedSignIn(t *testing.T) {
	srv := newServer(t)
	for _, rt := range []struct{ method, path string }{
		{"GET", "/shelves"},
		{"POST", "/shelves"},
		{"PATCH", "/shelves/1"},
		{"DELETE", "/shelves/1"},
		{"PUT", "/shelves/1/books/2"},
		{"DELETE", "/shelves/1/books/2"},
		{"GET", "/tags"},
		{"POST", "/tags"},
		{"PATCH", "/tags/1"},
		{"DELETE", "/tags/1"},
		{"PUT", "/library/1/tags/2"},
		{"DELETE", "/library/1/tags/2"},
	} {
		wantUnauthorized(t, request(t, srv, rt.method, Prefix+rt.path, "", ""))
	}
}

// wantBody checks a response's status and its exact body.
func wantBody(t *testing.T, resp *http.Response, status int, want string) {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(b)); resp.StatusCode != status || got != want {
		t.Errorf("got %d %s\nwant %d %s", resp.StatusCode, got, status, want)
	}
}

// links lists the rows of shelf_books and book_tags, like
// "shelf 1 book 3, tag 2 book 3".
func links(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(),
		`SELECT 'shelf', l.shelf_id, b.id FROM shelf_books l JOIN books b ON b.work_id = l.work_id UNION ALL
		 SELECT 'tag', l.tag_id, b.id FROM book_tags l JOIN books b ON b.work_id = l.work_id ORDER BY 1, 2, 3`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var kind string
		var id, bookID int64
		if err := rows.Scan(&kind, &id, &bookID); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s %d book %d", kind, id, bookID))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, ", ")
}

// Clients see these exact bodies: a shelf always has a position, even 0,
// and a tag never does.
func TestShelfTagJSON(t *testing.T) {
	srv := newServer(t)
	send := func(method, path, body string) *http.Response {
		t.Helper()
		return request(t, srv, method, Prefix+path, srv.token, body)
	}
	wantBody(t, send("GET", "/shelves", ""), 200, `{"items":[],"next_cursor":null}`)
	wantBody(t, send("GET", "/tags", ""), 200, `{"items":[],"next_cursor":null}`)
	wantBody(t, send("POST", "/shelves", `{"name":"SF"}`), 201, `{"id":1,"name":"SF","position":0,"book_count":0}`)
	wantBody(t, send("POST", "/tags", `{"name":"fav"}`), 201, `{"id":1,"name":"fav","book_count":0}`)
	wantBody(t, send("PATCH", "/shelves/1", `{"name":"Sci-Fi","position":3}`), 200, `{"id":1,"name":"Sci-Fi","position":3,"book_count":0}`)
	wantBody(t, send("PATCH", "/shelves/1", `{}`), 200, `{"id":1,"name":"Sci-Fi","position":3,"book_count":0}`)
	wantBody(t, send("PATCH", "/tags/1", `{"name":"Fav"}`), 200, `{"id":1,"name":"Fav","book_count":0}`)
	wantBody(t, send("GET", "/shelves", ""), 200, `{"items":[{"id":1,"name":"Sci-Fi","position":3,"book_count":0}],"next_cursor":null}`)
	wantBody(t, send("GET", "/tags", ""), 200, `{"items":[{"id":1,"name":"Fav","book_count":0}],"next_cursor":null}`)

	// A tag has no position to set.
	wantBody(t, send("PATCH", "/tags/1", `{"position":1}`), 400, `{"error":{"code":"invalid_json","message":"unknown field \"position\""}}`)
	wantError(t, send("POST", "/tags", `{"name":"x","position":1}`), 400, "invalid_json")

	// A wrong type is described with the name of the Go type it goes into.
	const wrongType = `{"error":{"code":"invalid_json","message":"body must be a JSON object of the documented shape: json: cannot unmarshal number into Go struct field %s.name of type string"}}`
	wantBody(t, send("POST", "/shelves", `{"name":5}`), 400, fmt.Sprintf(wrongType, "shelfBody"))
	wantBody(t, send("POST", "/tags", `{"name":5}`), 400, fmt.Sprintf(wrongType, "nameBody"))

	// Taken and blank names, on create and rename.
	send("POST", "/tags", `{"name":"other"}`)
	wantBody(t, send("PATCH", "/tags/1", `{"name":"OTHER"}`), 409, `{"error":{"code":"tag_exists","message":"you already have a tag with this name (ignoring case)"}}`)
	wantBody(t, send("PATCH", "/tags/1", `{}`), 422, `{"error":{"code":"invalid_field","message":"name must not be blank"}}`)
	wantBody(t, send("POST", "/shelves", `{"name":"sci-fi"}`), 409, `{"error":{"code":"shelf_exists","message":"you already have a shelf with this name (ignoring case)"}}`)
	wantBody(t, send("POST", "/shelves", `{"name":"x","position":1000001}`), 422, `{"error":{"code":"invalid_field","message":"position must be a whole number from 0 to 1000000"}}`)

	// The export lists them in the same shape.
	b, err := io.ReadAll(send("GET", "/export", "").Body)
	if err != nil {
		t.Fatal(err)
	}
	want := `"shelves":[{"id":1,"name":"Sci-Fi","position":3,"book_count":0}],` +
		`"tags":[{"id":1,"name":"Fav","book_count":0},{"id":2,"name":"other","book_count":0}]`
	if !strings.Contains(string(b), want) {
		t.Errorf("export = %s\nwant it to contain %s", b, want)
	}
}

// Shelf, tag and book ids are all numbers, so a handler that swaps two of
// them would still find rows here: every id from 1 to 3 is a book, a
// shelf and a tag.
func TestShelfTagLinkIDs(t *testing.T) {
	srv := newServer(t)
	for i := 1; i <= 3; i++ {
		insertBook(t, srv.db, fmt.Sprintf("Book %d", i))
		for _, path := range []string{"/shelves", "/tags"} {
			decode(t, request(t, srv, "POST", Prefix+path, srv.token, fmt.Sprintf(`{"name":"n%d"}`, i)), 201, nil)
		}
	}
	for _, step := range []struct{ method, path, links string }{
		{"PUT", "/shelves/1/books/3", "shelf 1 book 3"},
		{"PUT", "/library/3/tags/2", "shelf 1 book 3, tag 2 book 3"},
		{"PUT", "/shelves/3/books/1", "shelf 1 book 3, shelf 3 book 1, tag 2 book 3"},
		{"PUT", "/library/2/tags/3", "shelf 1 book 3, shelf 3 book 1, tag 2 book 3, tag 3 book 2"},
		{"DELETE", "/shelves/1/books/3", "shelf 3 book 1, tag 2 book 3, tag 3 book 2"},
		{"DELETE", "/library/3/tags/2", "shelf 3 book 1, tag 3 book 2"},
	} {
		decode(t, request(t, srv, step.method, Prefix+step.path, srv.token, ""), 204, nil)
		if got := links(t, srv.db); got != step.links {
			t.Fatalf("after %s %s: %s; want %s", step.method, step.path, got, step.links)
		}
	}

	for _, tc := range []struct{ path, code, message string }{
		// The first bad id in the path is the one named.
		{"/shelves/x/books/y", "invalid_id", "id must be a positive integer"},
		{"/shelves/1/books/y", "invalid_id", "book_id must be a positive integer"},
		{"/library/x/tags/y", "invalid_id", "book_id must be a positive integer"},
		{"/library/1/tags/y", "invalid_id", "tag_id must be a positive integer"},
	} {
		for _, method := range []string{"PUT", "DELETE"} {
			wantBody(t, request(t, srv, method, Prefix+tc.path, srv.token, ""), 400,
				fmt.Sprintf(`{"error":{"code":%q,"message":%q}}`, tc.code, tc.message))
		}
	}
	// With both ids unknown, the shelf or tag is the one reported.
	wantError(t, request(t, srv, "PUT", Prefix+"/shelves/99/books/98", srv.token, ""), 404, "shelf_not_found")
	wantError(t, request(t, srv, "PUT", Prefix+"/library/98/tags/99", srv.token, ""), 404, "tag_not_found")
	// Removing a book that doesn't exist from a shelf that does is fine.
	decode(t, request(t, srv, "DELETE", Prefix+"/shelves/1/books/98", srv.token, ""), 204, nil)
	decode(t, request(t, srv, "DELETE", Prefix+"/library/98/tags/1", srv.token, ""), 204, nil)
}

func TestOtherUsersShelfTag(t *testing.T) {
	srv := newServer(t)
	bid := insertBook(t, srv.db, "Dune")
	decode(t, request(t, srv, "POST", Prefix+"/shelves", srv.token, `{"name":"SF"}`), 201, nil)
	decode(t, request(t, srv, "POST", Prefix+"/tags", srv.token, `{"name":"fav"}`), 201, nil)
	decode(t, request(t, srv, "PUT", fmt.Sprintf("%s/shelves/1/books/%d", Prefix, bid), srv.token, ""), 204, nil)
	decode(t, request(t, srv, "PUT", fmt.Sprintf("%s/library/%d/tags/1", Prefix, bid), srv.token, ""), 204, nil)

	_, other := authtest.Login(t, srv.db)
	for _, tc := range []struct{ method, path, body, code string }{
		{"PATCH", "/shelves/1", `{"name":"Mine","position":2}`, "shelf_not_found"},
		{"DELETE", "/shelves/1", "", "shelf_not_found"},
		{"PUT", fmt.Sprintf("/shelves/1/books/%d", bid), "", "shelf_not_found"},
		{"DELETE", fmt.Sprintf("/shelves/1/books/%d", bid), "", "shelf_not_found"},
		{"PATCH", "/tags/1", `{"name":"Mine"}`, "tag_not_found"},
		{"DELETE", "/tags/1", "", "tag_not_found"},
		{"PUT", fmt.Sprintf("/library/%d/tags/1", bid), "", "tag_not_found"},
		{"DELETE", fmt.Sprintf("/library/%d/tags/1", bid), "", "tag_not_found"},
		{"GET", "/library?tag=1", "", "tag_not_found"},
	} {
		wantError(t, request(t, srv, tc.method, Prefix+tc.path, other, tc.body), 404, tc.code)
	}
	wantBody(t, request(t, srv, "GET", Prefix+"/tags", other, ""), 200, `{"items":[],"next_cursor":null}`)
	wantBody(t, request(t, srv, "GET", Prefix+"/library", other, ""), 200, `{"items":[],"next_cursor":null}`)

	// Nothing of the owner's changed.
	wantBody(t, request(t, srv, "GET", Prefix+"/shelves", srv.token, ""), 200, `{"items":[{"id":1,"name":"SF","position":0,"book_count":1}],"next_cursor":null}`)
	wantBody(t, request(t, srv, "GET", Prefix+"/tags", srv.token, ""), 200, `{"items":[{"id":1,"name":"fav","book_count":1}],"next_cursor":null}`)
}

func TestShelfTagAllow(t *testing.T) {
	srv := newServer(t)
	for path, allow := range map[string]string{
		"/shelves":           "GET, HEAD, POST",
		"/shelves/1":         "PATCH, DELETE",
		"/shelves/1/books/2": "PUT, DELETE",
		"/tags":              "GET, HEAD, POST",
		"/tags/1":            "PATCH, DELETE",
		"/library/1/tags/2":  "PUT, DELETE",
	} {
		resp, _ := do(t, srv, "OPTIONS", Prefix+path)
		if got := resp.Header.Get("Allow"); resp.StatusCode != 405 || got != allow {
			t.Errorf("%s: %d, Allow %q; want 405, %q", path, resp.StatusCode, got, allow)
		}
	}
}
