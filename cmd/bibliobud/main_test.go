package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/books/bookstest"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
	"github.com/bibliobud/bibliobud/internal/deadline"
	"github.com/bibliobud/bibliobud/internal/library"
	"github.com/bibliobud/bibliobud/internal/realip"
)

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
		{"cross-site add user is rejected", "POST", "/api/v1/users", "cross-site", http.StatusForbidden, "cross_origin"},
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

// TestAddUserCrossOrigin checks that another site can't use the owner's
// session to add a user.
func TestAddUserCrossOrigin(t *testing.T) {
	conn := dbtest.Open(t)
	svc, err := newServices(slog.New(slog.DiscardHandler), conn, config{Signup: "closed"})
	if err != nil {
		t.Fatal(err)
	}
	h, err := newHandler(slog.New(slog.NewTextHandler(io.Discard, nil)), svc, nil, deadline.Default)
	if err != nil {
		t.Fatal(err)
	}
	_, token := authtest.Login(t, conn) // the first account: the owner
	for _, tt := range []struct {
		site string
		want int
	}{
		{"cross-site", http.StatusForbidden},
		{"same-origin", http.StatusSeeOther},
	} {
		form := "username=mallory&password=long+enough&confirm_password=long+enough"
		req := httptest.NewRequest("POST", "/users", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", tt.site)
		authtest.AddCookie(req, token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tt.want {
			t.Errorf("%s: status %d, want %d", tt.site, rec.Code, tt.want)
		}
	}
}

func testHandler(t *testing.T) http.Handler {
	t.Helper()
	return testHandlerLogging(t, io.Discard)
}

// testHandlerLogging is testHandler with its log written to logTo.
func testHandlerLogging(t *testing.T, logTo io.Writer) http.Handler {
	t.Helper()
	svc, err := newServices(slog.New(slog.DiscardHandler), dbtest.Open(t), config{Signup: "closed"})
	if err != nil {
		t.Fatal(err)
	}
	h, err := newHandler(slog.New(slog.NewTextHandler(logTo, nil)), svc, nil, deadline.Default)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// TestNewServicesContact checks that the Open Library contact reaches the
// books service: books.New rejects a contact that isn't a bare address.
func TestNewServicesContact(t *testing.T) {
	conn := dbtest.Open(t)
	if _, err := newServices(slog.New(slog.DiscardHandler), conn, config{Signup: "closed", OpenLibraryContact: "admin@example.org"}); err != nil {
		t.Fatal(err)
	}
	if _, err := newServices(slog.New(slog.DiscardHandler), conn, config{Signup: "closed", OpenLibraryContact: "Admin <admin@example.org>"}); err == nil {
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
	h, err := newHandler(slog.New(slog.NewTextHandler(io.Discard, nil)), svc, nil, deadline.Default)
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
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("API search during the web's backoff: status %d, want 503", rec.Code)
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

// TestHandlerTrustedProxies checks newHandler resolves the client behind
// trusted proxies only: the signup page's plain-HTTP notice follows the
// forwarded scheme from a trusted peer and ignores it from anyone else.
func TestHandlerTrustedProxies(t *testing.T) {
	const notice = "This connection isn't encrypted"
	for _, tt := range []struct {
		proxies string
		want    bool
	}{
		{"192.0.2.1", false}, // httptest's RemoteAddr: the header is believed
		{"none", true},       // forged header ignored; the peer is remote
	} {
		ps, err := realip.ParseProxies(tt.proxies)
		if err != nil {
			t.Fatal(err)
		}
		svc, err := newServices(slog.New(slog.DiscardHandler), dbtest.Open(t), config{Signup: "closed"})
		if err != nil {
			t.Fatal(err)
		}
		h, err := newHandler(slog.New(slog.NewTextHandler(io.Discard, nil)), svc, ps, deadline.Default)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "/signup", nil) // /login redirects here with no users
		req.Header.Set("X-Forwarded-For", "203.0.113.9")
		req.Header.Set("X-Forwarded-Proto", "https")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := strings.Contains(rec.Body.String(), notice); rec.Code != http.StatusOK || got != tt.want {
			t.Errorf("proxies %q: status %d, notice %v; want 200, %v", tt.proxies, rec.Code, got, tt.want)
		}
	}
}
