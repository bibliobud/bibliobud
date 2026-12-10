package api

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
)

func TestShelvesAPI(t *testing.T) {
	srv := newServer(t)
	bid := insertBook(t, srv.db, "Dune")

	var l struct {
		Items      []shelfJSON `json:"items"`
		NextCursor *string     `json:"next_cursor"`
	}
	decode(t, request(t, srv, "GET", Prefix+"/shelves", srv.token, ""), http.StatusOK, &l)
	if l.Items == nil || len(l.Items) != 0 || l.NextCursor != nil {
		t.Fatalf("empty list = %+v", l)
	}

	var sh shelfJSON
	decode(t, request(t, srv, "POST", Prefix+"/shelves", srv.token, `{"name": " Favourites "}`), http.StatusCreated, &sh)
	if sh.ID == 0 || sh.Name != "Favourites" || sh.Position != 0 || sh.BookCount != 0 {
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
	if sh.Name != "Favourites" || sh.Position != 4 || sh.BookCount != 1 {
		t.Fatalf("patched = %+v", sh)
	}
	decode(t, request(t, srv, "PATCH", path, srv.token, `{"name": "Best"}`), http.StatusOK, &sh)
	if sh.Name != "Best" || sh.Position != 4 {
		t.Fatalf("renamed = %+v", sh)
	}
	wantError(t, request(t, srv, "PATCH", path, srv.token, `{"name": null}`), 400, "invalid_json")
	wantError(t, request(t, srv, "PATCH", path, srv.token, `{"position": "1"}`), 400, "invalid_json")
	wantError(t, request(t, srv, "PATCH", path, srv.token, `{"book_count": 1}`), 400, "invalid_json")
	var other shelfJSON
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

	var tag tagJSON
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
		Items []tagJSON `json:"items"`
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
	var sh shelfJSON
	var tag tagJSON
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
