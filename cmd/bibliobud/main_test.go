package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/books/bookstest"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
	"github.com/bibliobud/bibliobud/internal/library"
)

func TestLoadConfig(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		t.Setenv("BIBLIOBUD_ADDR", "")
		t.Setenv("BIBLIOBUD_DB", "")
		t.Setenv("BIBLIOBUD_OPENLIBRARY_CONTACT", "")
		t.Setenv("BIBLIOBUD_SIGNUP", "")
		c, err := loadConfig(nil)
		if err != nil {
			t.Fatal(err)
		}
		want := config{Addr: ":8080", DB: "./data/bibliobud.db", Signup: "closed", SessionLifetime: 4 * time.Hour}
		if c != want {
			t.Fatalf("got %+v, want %+v", c, want)
		}
	})

	t.Run("overrides", func(t *testing.T) {
		t.Setenv("BIBLIOBUD_ADDR", "127.0.0.1:9000")
		t.Setenv("BIBLIOBUD_DB", "/data/b.db")
		t.Setenv("BIBLIOBUD_SIGNUP", "open")
		t.Setenv("BIBLIOBUD_OPENLIBRARY_CONTACT", " admin@example.org ")
		c, err := loadConfig([]string{"--session-lifetime", "90m"})
		if err != nil {
			t.Fatal(err)
		}
		want := config{Addr: "127.0.0.1:9000", DB: "/data/b.db", Signup: "open", SessionLifetime: 90 * time.Minute,
			OpenLibraryContact: "admin@example.org"}
		if c != want {
			t.Fatalf("got %+v, want %+v", c, want)
		}
	})

	t.Run("flag spellings", func(t *testing.T) {
		t.Setenv("BIBLIOBUD_SIGNUP", "")
		for _, args := range [][]string{
			{"--session-lifetime", "2h"},
			{"--session-lifetime=2h"},
			{"-session-lifetime", "2h"},
		} {
			c, err := loadConfig(args)
			if err != nil || c.SessionLifetime != 2*time.Hour {
				t.Errorf("loadConfig(%q) = %v, %v; want 2h", args, c.SessionLifetime, err)
			}
		}
	})

	t.Run("invalid", func(t *testing.T) {
		t.Setenv("BIBLIOBUD_SIGNUP", "maybe")
		if _, err := loadConfig(nil); err == nil {
			t.Fatal("expected an error for BIBLIOBUD_SIGNUP=maybe")
		}
		t.Setenv("BIBLIOBUD_SIGNUP", "")
		t.Setenv("BIBLIOBUD_OPENLIBRARY_CONTACT", "Admin <admin@example.org>")
		if _, err := loadConfig(nil); err == nil {
			t.Fatal("expected an error for a contact that is not a bare address")
		}
		t.Setenv("BIBLIOBUD_OPENLIBRARY_CONTACT", "")
		for _, args := range [][]string{
			{"--session-lifetime", "4"},    // no unit
			{"--session-lifetime", "10s"},  // too short
			{"--session-lifetime", "-1h"},  // negative
			{"-session-lifetme", "1h"},     // unknown flag
			{"--session-lifetime=1h", "x"}, // stray argument
		} {
			if _, err := loadConfig(args); err == nil {
				t.Errorf("loadConfig(%q) succeeded", args)
			}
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
	svc, err := newServices(dbtest.Open(t), config{Signup: "closed"})
	if err != nil {
		t.Fatal(err)
	}
	h, err := newHandler(slog.New(slog.NewTextHandler(io.Discard, nil)), svc)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// TestNewServicesContact checks that the Open Library contact reaches the
// books service: books.New rejects a contact that isn't a bare address.
func TestNewServicesContact(t *testing.T) {
	conn := dbtest.Open(t)
	if _, err := newServices(conn, config{Signup: "closed", OpenLibraryContact: "admin@example.org"}); err != nil {
		t.Fatal(err)
	}
	if _, err := newServices(conn, config{Signup: "closed", OpenLibraryContact: "Admin <admin@example.org>"}); err == nil {
		t.Error("newServices accepted a bad contact; is it passed to books.New?")
	}
}

// TestHandlerSharesOpenLibrary checks that the web UI and the API use one
// books.Service, so Open Library's limit covers the whole process: a 429
// seen by a web search stops the API from asking too.
func TestHandlerSharesOpenLibrary(t *testing.T) {
	conn := dbtest.Open(t)
	booksSvc, ol := bookstest.NewService(t, conn)
	svc := services{auth: authtest.NewService(t, conn), books: booksSvc, lib: library.New(conn)}
	h, err := newHandler(slog.New(slog.NewTextHandler(io.Discard, nil)), svc)
	if err != nil {
		t.Fatal(err)
	}
	_, token := authtest.Login(t, conn)
	ol.FailWithRetryAfter(http.StatusTooManyRequests, "60")

	req := httptest.NewRequest("GET", "/search?q=fox&source=openlibrary", nil)
	authtest.AddCookie(req, token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || ol.Requests.Load() != 1 {
		t.Fatalf("web search: status %d, %d upstream requests; want 200, 1", rec.Code, ol.Requests.Load())
	}

	ol.FailWith(0)
	req = httptest.NewRequest("GET", "/api/v1/books/search?q=fox&source=openlibrary", nil)
	authtest.Authorize(req, token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Errorf("API search during the web's backoff: status %d, want 502", rec.Code)
	}
	if n := ol.Requests.Load(); n != 1 {
		t.Errorf("upstream requests = %d; the API ignored the web's backoff", n)
	}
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
