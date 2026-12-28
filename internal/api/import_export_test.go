package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/importer"
)

// upload posts content as a multipart file field named field.
func upload(t *testing.T, srv *testServer, path, field, content string) *http.Response {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile(field, "export.csv")
	if err != nil {
		t.Fatal(err)
	}
	fw.Write([]byte(content))
	mw.Close()
	req, err := http.NewRequest("POST", srv.URL+Prefix+path, &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	authtest.Authorize(req, srv.token)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Example:
//
//	POST /api/v1/import/hardcover   (multipart/form-data, field "file")
//	200 {"source":"hardcover","created":8,"updated":0,"skipped":1,"failed":0,"error_count":3,
//	     "errors":[{"row":9,"message":"ignored status \"Reading Soon\": not a known Hardcover status"}, ...]}
func TestImportAPI(t *testing.T) {
	srv := newServer(t)
	csv := readFile(t, "../importer/hardcover/testdata/hardcover.csv")

	for i, want := range []importResultJSON{
		{Source: "hardcover", Created: 8, Skipped: 1, ErrorCount: 3, ReplacedRatings: []replacedRatingJSON{}, LikelyMatches: []likelyMatchJSON{}},
		{Source: "hardcover", Updated: 8, Skipped: 1, ErrorCount: 3, ReplacedRatings: []replacedRatingJSON{}, LikelyMatches: []likelyMatchJSON{}},
	} {
		resp := upload(t, srv, "/import/hardcover", "file", csv)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("run %d: status %d: %+v", i, resp.StatusCode, decodeError(t, resp))
		}
		var got importResultJSON
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if len(got.Errors) != 3 || got.Errors[0].Row != 9 {
			t.Errorf("run %d: errors = %+v", i, got.Errors)
		}
		got.Errors = nil
		if !reflect.DeepEqual(got, want) {
			t.Errorf("run %d: %+v, want %+v", i, got, want)
		}
	}

	resp := upload(t, srv, "/import/goodreads", "file", readFile(t, "../importer/goodreads/testdata/goodreads.csv"))
	var gr importResultJSON
	json.NewDecoder(resp.Body).Decode(&gr)
	if resp.StatusCode != http.StatusOK || gr.Created != 4 || gr.Updated != 2 {
		t.Errorf("goodreads: %d %+v", resp.StatusCode, gr)
	}
	if r := gr.ReplacedRatings; len(r) != 2 || r[1].Book.Title != "Shared Shelf Story" || r[1].Old != 4.5 || r[1].New != 4 {
		t.Errorf("replaced ratings = %+v", r)
	}
}

func TestImportAPIErrors(t *testing.T) {
	srv := newServer(t)
	for _, tc := range []struct {
		name   string
		resp   func() *http.Response
		status int
		code   string
	}{
		{"unknown source", func() *http.Response { return upload(t, srv, "/import/amazon", "file", "a") },
			http.StatusNotFound, "unknown_source"},
		{"not multipart", func() *http.Response {
			return request(t, srv, "POST", Prefix+"/import/goodreads", srv.token, `{"file":"x"}`)
		}, http.StatusBadRequest, "invalid_upload"},
		{"wrong field", func() *http.Response { return upload(t, srv, "/import/goodreads", "csv", "a") },
			http.StatusBadRequest, "invalid_upload"},
		{"wrong columns", func() *http.Response {
			return upload(t, srv, "/import/goodreads", "file", readFile(t, "../importer/hardcover/testdata/hardcover.csv"))
		}, http.StatusUnprocessableEntity, "invalid_csv"},
		{"too large", func() *http.Response {
			return upload(t, srv, "/import/goodreads", "file", strings.Repeat("x", importer.MaxUpload+1))
		}, http.StatusRequestEntityTooLarge, "request_too_large"},
		{"too large before the file", func() *http.Response {
			return upload(t, srv, "/import/goodreads", "other", strings.Repeat("x", importer.MaxUpload+1))
		}, http.StatusRequestEntityTooLarge, "request_too_large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := tc.resp()
			body := decodeError(t, resp)
			if resp.StatusCode != tc.status || body.Error.Code != tc.code {
				t.Errorf("status %d %+v, want %d %s", resp.StatusCode, body.Error, tc.status, tc.code)
			}
		})
	}
}

// Example:
//
//	GET /api/v1/export
//	200 Content-Disposition: attachment; filename="bibliobud-export-2026-12-09.json"
//	{"format":"bibliobud","version":2,"exported_at":"...","user":{...},
//	 "shelves":[{"id":1,"name":"Favourites","position":0,"book_count":1}, ...],
//	 "tags":[...], "library":[{"book":{...},"status":"read",...,"editions":[...],
//	 "readings":[{"id":7,"started_on":"2024-01-02","finished_on":null}, ...],
//	 "copies":[...],"shelves":[...],"tags":[...]}]}
func TestExportAPI(t *testing.T) {
	srv := newServer(t)
	upload(t, srv, "/import/hardcover", "file", readFile(t, "../importer/hardcover/testdata/hardcover.csv"))

	// Read the first book a second time.
	var before exportJSON
	decode(t, request(t, srv, "GET", Prefix+"/export", srv.token, ""), http.StatusOK, &before)
	decode(t, request(t, srv, "POST", fmt.Sprintf("%s/library/%d/readings", Prefix, *before.Library[0].Book.ID), srv.token,
		`{"started_on": "2025-05-03"}`), http.StatusCreated, nil)

	resp := request(t, srv, "GET", Prefix+"/export", srv.token, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, `attachment; filename="bibliobud-export-`) {
		t.Errorf("Content-Disposition = %q", cd)
	}
	var ex exportJSON
	if err := json.NewDecoder(resp.Body).Decode(&ex); err != nil {
		t.Fatal(err)
	}
	if ex.Format != "bibliobud" || ex.Version != 2 || ex.User.Username == "" || ex.ExportedAt.IsZero() {
		t.Errorf("header fields = %+v", ex)
	}
	if len(ex.Library) != 8 || len(ex.Shelves) != 3 || len(ex.Tags) != 2 {
		t.Fatalf("%d entries, %d shelves, %d tags; want 8, 3, 2", len(ex.Library), len(ex.Shelves), len(ex.Tags))
	}
	first := ex.Library[0] // oldest added: Shared Shelf Story, 2022-11-02
	if first.Book.Title != "Shared Shelf Story" || len(first.Copies) != 1 || len(first.Editions) != 1 || len(first.Shelves) != 2 || len(first.Tags) != 2 {
		t.Errorf("first = %+v", first)
	}

	if first.Rating == nil || *first.Rating != 4.5 {
		t.Errorf("rating = %v, want Hardcover's 4.5", first.Rating)
	}

	var dates []string
	for _, r := range first.Readings {
		dates = append(dates, deref(r.StartedOn)+"/"+deref(r.FinishedOn))
	}
	if want := []string{"2025-05-03/", "2022-12-01/2022-12-31"}; !slices.Equal(dates, want) {
		t.Errorf("readings = %q, want %q", dates, want)
	}
	if deref(first.StartedOn) != "2025-05-03" || first.FinishedOn != nil {
		t.Errorf("dates = %v, %v; want the newest reading's", first.StartedOn, first.FinishedOn)
	}

	// Empty library: arrays, not null.
	_, token := authtest.Login(t, srv.db)
	resp = request(t, srv, "GET", Prefix+"/export", token, "")
	var raw map[string]json.RawMessage
	json.NewDecoder(resp.Body).Decode(&raw)
	for _, k := range []string{"shelves", "tags", "library"} {
		if string(raw[k]) != "[]" {
			t.Errorf("%s = %s, want []", k, raw[k])
		}
	}
}

func TestPortabilityNeedsLogin(t *testing.T) {
	srv := newServer(t)
	wantUnauthorized(t, request(t, srv, "GET", Prefix+"/export", "", ""))
	wantUnauthorized(t, request(t, srv, "POST", Prefix+"/import/goodreads", "", ""))
}
