package routing

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAllowed(t *testing.T) {
	patterns := []string{"GET /x/new", "GET /x/{id}", "POST /x/{id}", "DELETE /x/{id}/y", "GET /{$}"}
	mux := http.NewServeMux() // must not panic: no method-less patterns
	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	for _, p := range patterns {
		mux.Handle(p, ok)
	}
	mux.Handle("/", ok)

	tests := []struct{ method, path, want string }{
		{"DELETE", "/x/new", "GET, HEAD, POST"}, // POST /x/{id} takes /x/new too
		{"PUT", "/x/1", "GET, HEAD, POST"},
		{"GET", "/x/1/y", "DELETE"},
		{"POST", "/", "GET, HEAD"},
		{"GET", "/nope", ""},
		{"GET", "/x/1/z", ""},
	}
	for _, tt := range tests {
		r := httptest.NewRequest(tt.method, tt.path, nil)
		if got := Allowed(mux, r, patterns); got != tt.want {
			t.Errorf("%s %s: Allowed = %q, want %q", tt.method, tt.path, got, tt.want)
		}
	}
}
