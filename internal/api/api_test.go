package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bibliobud/bibliobud/internal/db/dbtest"
)

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	New(slog.New(slog.NewTextHandler(io.Discard, nil)), dbtest.Open(t)).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func do(t *testing.T, srv *httptest.Server, method, path string) (*http.Response, errorBody) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body errorBody
	if resp.Header.Get("Content-Type") == "application/json; charset=utf-8" {
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
	}
	return resp, body
}

// TestRoutes covers every route in docs/design.md. Until a handler is
// implemented it answers 501 not_implemented.
func TestRoutes(t *testing.T) {
	routes := []struct{ method, path string }{
		{"POST", "/session"},
		{"DELETE", "/session"},
		{"GET", "/me"},

		{"GET", "/books/isbn/9780140328721"},
		{"GET", "/books/search?q=dune"},
		{"POST", "/books"},

		{"GET", "/library"},
		{"GET", "/library/1"},
		{"PUT", "/library/1"},
		{"DELETE", "/library/1"},

		{"POST", "/library/1/copies"},
		{"PATCH", "/copies/1"},
		{"DELETE", "/copies/1"},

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

		{"POST", "/import/goodreads"},
		{"GET", "/export"},
	}

	srv := newServer(t)
	for _, rt := range routes {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			resp, body := do(t, srv, rt.method, Prefix+rt.path)
			if resp.StatusCode != http.StatusNotImplemented {
				t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusNotImplemented)
			}
			if body.Error.Code != "not_implemented" || body.Error.Message == "" {
				t.Fatalf("error = %+v, want code not_implemented with a message", body.Error)
			}
		})
	}
}

func TestBadRequests(t *testing.T) {
	tests := []struct {
		method, path string
		code         string
	}{
		{"GET", "/library/abc", "invalid_id"},
		{"GET", "/library/0", "invalid_id"},
		{"GET", "/library/+1", "invalid_id"},
		{"GET", "/library/007", "invalid_id"},
		{"PATCH", "/copies/-1", "invalid_id"},
		{"PUT", "/shelves/1/books/x", "invalid_id"},
		{"DELETE", "/library/1/tags/x", "invalid_id"},
		{"GET", "/books/search", "missing_query"},
		{"GET", "/books/search?q=%20", "missing_query"},
	}

	srv := newServer(t)
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			resp, body := do(t, srv, tt.method, Prefix+tt.path)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusBadRequest)
			}
			if body.Error.Code != tt.code {
				t.Fatalf("code = %q, want %q", body.Error.Code, tt.code)
			}
		})
	}
}

func TestUnknownRoute(t *testing.T) {
	srv := newServer(t)
	for _, path := range []string{"/nope", "/library/1/nope", "/library/"} {
		t.Run(path, func(t *testing.T) {
			resp, body := do(t, srv, "GET", Prefix+path)
			if resp.StatusCode != http.StatusNotFound {
				t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusNotFound)
			}
			if body.Error.Code != "not_found" {
				t.Fatalf("code = %q, want not_found", body.Error.Code)
			}
		})
	}
}

func TestMethodNotAllowed(t *testing.T) {
	tests := []struct {
		method, path, allow string
	}{
		{"PATCH", "/me", "GET, HEAD"},
		{"GET", "/session", "POST, DELETE"},
		{"POST", "/library/1", "GET, HEAD, PUT, DELETE"},
		{"GET", "/shelves/1/books/2", "PUT, DELETE"},
	}

	srv := newServer(t)
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			resp, body := do(t, srv, tt.method, Prefix+tt.path)
			if resp.StatusCode != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusMethodNotAllowed)
			}
			if body.Error.Code != "method_not_allowed" {
				t.Fatalf("code = %q, want method_not_allowed", body.Error.Code)
			}
			if got := resp.Header.Get("Allow"); got != tt.allow {
				t.Fatalf("Allow = %q, want %q", got, tt.allow)
			}
		})
	}
}

func TestListShape(t *testing.T) {
	tests := []struct {
		name string
		l    list[int]
		want string
	}{
		{"nil items, last page", newList[int](nil, ""), `{"items":[],"next_cursor":null}`},
		{"more pages", newList([]int{1, 2}, "abc"), `{"items":[1,2],"next_cursor":"abc"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.l)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Fatalf("got %s, want %s", got, tt.want)
			}
		})
	}
}
