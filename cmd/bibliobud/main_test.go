package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/db/dbtest"
)

func TestLoadConfig(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		t.Setenv("BIBLIOBUD_ADDR", "")
		t.Setenv("BIBLIOBUD_DB", "")
		t.Setenv("BIBLIOBUD_SIGNUP", "")
		c, err := loadConfig()
		if err != nil {
			t.Fatal(err)
		}
		want := config{Addr: ":8080", DB: "./data/bibliobud.db", Signup: "closed"}
		if c != want {
			t.Fatalf("got %+v, want %+v", c, want)
		}
	})

	t.Run("overrides", func(t *testing.T) {
		t.Setenv("BIBLIOBUD_ADDR", "127.0.0.1:9000")
		t.Setenv("BIBLIOBUD_DB", "/data/b.db")
		t.Setenv("BIBLIOBUD_SIGNUP", "open")
		c, err := loadConfig()
		if err != nil {
			t.Fatal(err)
		}
		want := config{Addr: "127.0.0.1:9000", DB: "/data/b.db", Signup: "open"}
		if c != want {
			t.Fatalf("got %+v, want %+v", c, want)
		}
	})

	t.Run("invalid signup", func(t *testing.T) {
		t.Setenv("BIBLIOBUD_SIGNUP", "maybe")
		if _, err := loadConfig(); err == nil {
			t.Fatal("expected an error for BIBLIOBUD_SIGNUP=maybe")
		}
	})
}

func TestHandlerCrossOrigin(t *testing.T) {
	h := testHandler(t)

	tests := []struct {
		name         string
		method       string
		path         string
		secFetchSite string
		wantStatus   int
		wantCode     string
	}{
		{"cross-site POST is rejected", "POST", "/api/v1/books", "cross-site", http.StatusForbidden, "cross_origin"},
		{"cross-site DELETE is rejected", "DELETE", "/api/v1/copies/1", "cross-site", http.StatusForbidden, "cross_origin"},
		{"same-origin POST passes", "POST", "/api/v1/books", "same-origin", http.StatusUnauthorized, "unauthorized"},
		{"non-browser POST passes", "POST", "/api/v1/books", "", http.StatusUnauthorized, "unauthorized"},
		{"cross-site GET passes", "GET", "/api/v1/me", "cross-site", http.StatusUnauthorized, "unauthorized"},
		{"cross-site login is rejected", "POST", "/api/v1/session", "cross-site", http.StatusForbidden, "cross_origin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			if tt.secFetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tt.secFetchSite)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			var body struct {
				Error struct{ Code string } `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("body is not JSON: %q", rec.Body.String())
			}
			if body.Error.Code != tt.wantCode {
				t.Fatalf("code = %q, want %q", body.Error.Code, tt.wantCode)
			}
		})
	}
}

func testHandler(t *testing.T) http.Handler {
	t.Helper()
	h, err := newHandler(slog.New(slog.NewTextHandler(io.Discard, nil)), dbtest.Open(t), config{Signup: "closed"})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// TestHandlerRouting checks that the web UI and the API share the mux
// without stepping on each other: the API keeps its JSON errors under
// /api/v1/, and everything else gets HTML.
func TestHandlerRouting(t *testing.T) {
	h := testHandler(t)

	tests := []struct {
		name         string
		method       string
		path         string
		secFetchSite string
		wantStatus   int
		wantType     string
	}{
		{"home redirects to login", "GET", "/", "", http.StatusSeeOther, ""},
		{"login before any account redirects to signup", "GET", "/login", "", http.StatusSeeOther, ""},
		{"signup is HTML", "GET", "/signup", "", http.StatusOK, "text/html"},
		{"wrong web method is HTML 405", "GET", "/logout", "", http.StatusMethodNotAllowed, "text/html"},
		{"cross-site login is HTML 403", "POST", "/login", "cross-site", http.StatusForbidden, "text/html"},
		{"unknown web path is HTML 404", "GET", "/nope", "", http.StatusNotFound, "text/html"},
		{"unknown API path is JSON 404", "GET", "/api/v1/nope", "", http.StatusNotFound, "application/json"},
		{"wrong API method is JSON 405", "PATCH", "/api/v1/me", "", http.StatusMethodNotAllowed, "application/json"},
		{"cross-site web POST is HTML 403", "POST", "/", "cross-site", http.StatusForbidden, "text/html"},
		{"static file", "GET", "/static/app.css", "", http.StatusOK, "text/css"},
		{"favicon", "GET", "/favicon.ico", "", http.StatusOK, "image/svg+xml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			if tt.secFetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tt.secFetchSite)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, tt.wantType) {
				t.Fatalf("Content-Type = %q, want %s", ct, tt.wantType)
			}
		})
	}
}
