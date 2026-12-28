package api

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
)

func TestReadingsAPI(t *testing.T) {
	srv := newServer(t)
	bid := insertBook(t, srv.db, "Dune")
	entryPath := fmt.Sprintf("%s/library/%d", Prefix, bid)
	readingsPath := entryPath + "/readings"
	show := func(r readingJSON) string { return deref(r.StartedOn) + "/" + deref(r.FinishedOn) }
	want := func(newestDates string, readings ...string) {
		t.Helper()
		var d detailJSON
		decode(t, request(t, srv, "GET", entryPath, srv.token, ""), http.StatusOK, &d)
		got := []string{}
		for _, r := range d.Readings {
			got = append(got, show(r))
		}
		if fmt.Sprint(got) != fmt.Sprint(readings) {
			t.Errorf("readings = %q, want %q", got, readings)
		}
		if dates := deref(d.StartedOn) + "/" + deref(d.FinishedOn); dates != newestDates {
			t.Errorf("the entry's dates = %q, want %q", dates, newestDates)
		}
	}

	// Adding a reading puts the book in the library.
	var first, r readingJSON
	decode(t, request(t, srv, "POST", readingsPath, srv.token, `{"started_on": "2024-01-02", "finished_on": "2024-02-01"}`),
		http.StatusCreated, &first)
	if first.ID == 0 || show(first) != "2024-01-02/2024-02-01" {
		t.Fatalf("reading = %+v", first)
	}
	decode(t, request(t, srv, "POST", readingsPath, srv.token, ""), http.StatusCreated, &r)
	want("2024-01-02/2024-02-01", "2024-01-02/2024-02-01", "/")

	// PUT sets both dates; one that is left out is cleared.
	path := fmt.Sprintf("%s/readings/%d", Prefix, r.ID)
	decode(t, request(t, srv, "PUT", path, srv.token, `{"started_on": "2025-05-03"}`), http.StatusOK, &r)
	want("2025-05-03/", "2025-05-03/", "2024-01-02/2024-02-01")

	// PUT on the entry sets the newest reading's dates, both of them, or
	// leaves the readings alone.
	for _, body := range []string{`{"rating": 4}`, `{"started_on": null, "finished_on": null}`} {
		decode(t, request(t, srv, "PUT", entryPath, srv.token, body), http.StatusOK, nil)
		want("2025-05-03/", "2025-05-03/", "2024-01-02/2024-02-01")
	}
	decode(t, request(t, srv, "PUT", entryPath, srv.token, `{"finished_on": "2025-06-01"}`), http.StatusOK, nil)
	want("/2025-06-01", "/2025-06-01", "2024-01-02/2024-02-01")

	for _, rt := range [][2]string{{"POST", readingsPath}, {"PUT", path}} {
		wantError(t, request(t, srv, rt[0], rt[1], srv.token, `{"started_on": ""}`), 422, "invalid_field")
		wantError(t, request(t, srv, rt[0], rt[1], srv.token, `{"finished_on": "2024-02-30"}`), 422, "invalid_field")
		wantError(t, request(t, srv, rt[0], rt[1], srv.token, `{"status": "read"}`), 400, "invalid_json")
	}
	wantError(t, request(t, srv, "POST", Prefix+"/library/9999/readings", srv.token, `{}`), 404, "book_not_found")

	// Another user's reading is not found.
	_, other := authtest.Login(t, srv.db)
	wantError(t, request(t, srv, "PUT", path, other, `{}`), 404, "reading_not_found")
	wantError(t, request(t, srv, "DELETE", path, other, ""), 404, "reading_not_found")

	decode(t, request(t, srv, "DELETE", path, srv.token, ""), http.StatusNoContent, nil)
	wantError(t, request(t, srv, "DELETE", path, srv.token, ""), 404, "reading_not_found")
	want("2024-01-02/2024-02-01", "2024-01-02/2024-02-01")
}
