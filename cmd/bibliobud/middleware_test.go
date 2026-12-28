package main

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/api"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
	"github.com/bibliobud/bibliobud/internal/deadline"
	"github.com/bibliobud/bibliobud/internal/web"
)

// panicHandler wraps a handler that panics with v after doing pre in the
// real middleware chain (withMiddleware), with the real API and web error
// pages. The chain logs to logTo.
func panicHandler(t *testing.T, logTo io.Writer, pre func(w http.ResponseWriter), v any) http.Handler {
	t.Helper()
	svc, err := newServices(slog.New(slog.DiscardHandler), dbtest.Open(t), config{Signup: "closed"})
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(logTo, nil))
	a := api.New(logger, svc.auth, svc.books, svc.lib, svc.imp)
	ui, err := web.New(logger, svc.auth, svc.books, svc.lib, svc.imp)
	if err != nil {
		t.Fatal(err)
	}
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pre(w)
		panic(v)
	})
	return withMiddleware(logger, nil, deadline.Default, a, ui, inner)
}

func setHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Handler", "dropped")
	w.Header().Set("Content-Length", "12345")
}

func TestRecoverPanicsAPI(t *testing.T) {
	h := panicHandler(t, io.Discard, setHeaders, "boom")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, tlsRequest("GET", "/api/v1/me"))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != "internal_error" {
		t.Fatalf("body = %q (%v), want internal_error JSON", rec.Body.String(), err)
	}
	checkHeaders(t, rec)
}

func TestRecoverPanicsWeb(t *testing.T) {
	for _, tc := range []struct {
		name     string
		htmx     bool
		document bool
	}{
		{"page", false, true},
		{"htmx", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := panicHandler(t, io.Discard, setHeaders, "boom")
			req := tlsRequest("POST", "/books/1/entry")
			if tc.htmx {
				req.Header.Set("HX-Request", "true")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500", rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Errorf("Content-Type = %q, want text/html", ct)
			}
			b := rec.Body.String()
			if !strings.Contains(b, "Something went wrong on our side") {
				t.Errorf("body lacks the error message: %q", b)
			}
			if got := strings.Contains(b, "<!DOCTYPE html>"); got != tc.document {
				t.Errorf("full document = %v, want %v", got, tc.document)
			}
			checkHeaders(t, rec)
		})
	}
}

// checkHeaders checks that the security headers survive a panic and the
// handler's own are dropped.
func checkHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get("Content-Security-Policy"); got != contentSecurityPolicy {
		t.Errorf("Content-Security-Policy = %q", got)
	}
	if got := rec.Header().Get("Strict-Transport-Security"); got == "" {
		t.Error("Strict-Transport-Security was dropped")
	}
	if got := rec.Header().Get("X-Handler"); got != "" {
		t.Errorf("X-Handler = %q, want it dropped", got)
	}
	if got := rec.Header().Get("Content-Length"); got == "12345" {
		t.Error("the handler's Content-Length was kept")
	}
}

// TestRecoverPanicsAbort checks the cases where no 500 can be written:
// http.ErrAbortHandler passes through, and a panic after the response has
// started (by a write or a flush) aborts the connection.
func TestRecoverPanicsAbort(t *testing.T) {
	for _, tc := range []struct {
		name string
		pre  func(w http.ResponseWriter)
		v    any
	}{
		{"ErrAbortHandler", func(http.ResponseWriter) {}, http.ErrAbortHandler},
		{"after write", func(w http.ResponseWriter) { io.WriteString(w, "partial") }, "boom"},
		{"after WriteHeader", func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) }, "boom"},
		{"after flush", func(w http.ResponseWriter) { http.NewResponseController(w).Flush() }, "boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := panicHandler(t, io.Discard, tc.pre, tc.v)
			rec := httptest.NewRecorder()
			defer func() {
				if v := recover(); v != http.ErrAbortHandler {
					t.Errorf("panic = %v, want http.ErrAbortHandler", v)
				}
				if strings.Contains(rec.Body.String(), "internal_error") ||
					strings.Contains(rec.Body.String(), "Something went wrong") {
					t.Errorf("an error page was appended: %q", rec.Body.String())
				}
			}()
			h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/me", nil))
		})
	}
}

func TestRecoverPanicsPassesThrough(t *testing.T) {
	h := recoverPanics(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTeapot)
		}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusTeapot {
		t.Errorf("status = %d, want 418", rec.Code)
	}
}

// TestRequestLog checks that requests answered by the middleware itself
// are logged with the status the client got: panic recovery and
// cross-origin protection must run inside the request log.
func TestRequestLog(t *testing.T) {
	t.Run("panic", func(t *testing.T) {
		var logs strings.Builder
		h := panicHandler(t, &logs, setHeaders, "boom")
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/library", nil))
		for _, want := range []string{`msg="handler panic"`, "msg=request method=GET path=/library status=500"} {
			if !strings.Contains(logs.String(), want) {
				t.Errorf("log lacks %s:\n%s", want, logs.String())
			}
		}
	})
	t.Run("cross-origin", func(t *testing.T) {
		var logs strings.Builder
		h := testHandlerLogging(t, &logs)
		req := httptest.NewRequest("POST", "/login", nil)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		h.ServeHTTP(httptest.NewRecorder(), req)
		if want := "msg=request method=POST path=/login status=403"; !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %s:\n%s", want, logs.String())
		}
	})
}

// TestSecurityHeadersOnErrors checks that requests turned away before or
// by the routes still get the security headers. Panics are covered by
// TestRecoverPanicsAPI and TestRecoverPanicsWeb.
func TestSecurityHeadersOnErrors(t *testing.T) {
	h := testHandler(t)
	for _, tt := range []struct {
		method, path string
		wantStatus   int
	}{
		{"POST", "/login", http.StatusForbidden},
		{"POST", "/api/v1/session", http.StatusForbidden},
		{"GET", "/no-such-page", http.StatusNotFound},
		{"GET", "/api/v1/me", http.StatusUnauthorized},
	} {
		req := tlsRequest(tt.method, tt.path)
		req.Header.Set("Sec-Fetch-Site", "cross-site") // rejects the POSTs only
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tt.wantStatus {
			t.Errorf("%s %s: status = %d, want %d", tt.method, tt.path, rec.Code, tt.wantStatus)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != contentSecurityPolicy {
			t.Errorf("%s %s: Content-Security-Policy = %q", tt.method, tt.path, got)
		}
		if rec.Header().Get("Strict-Transport-Security") == "" {
			t.Errorf("%s %s: no Strict-Transport-Security", tt.method, tt.path)
		}
	}
}

// TestHandlerCSP checks that pages, static files, API responses and error
// pages all carry the Content-Security-Policy, and that the layout keeps
// htmx from injecting styles or evaluating code, which the policy would
// block.
func TestHandlerCSP(t *testing.T) {
	h := testHandler(t)
	for _, path := range []string{"/signup", "/static/app.css", "/api/v1/me", "/no-such-page"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if got := rec.Header().Get("Content-Security-Policy"); got != contentSecurityPolicy {
			t.Errorf("%s: Content-Security-Policy = %q", path, got)
		}
		if path != "/signup" {
			continue
		}
		body := rec.Body.String()
		for _, want := range []string{`"includeIndicatorStyles":false`, `"allowEval":false`, `"allowScriptTags":false`} {
			if !strings.Contains(body, want) {
				t.Errorf("htmx-config lacks %s", want)
			}
		}
		if strings.Contains(body, "<script>") || strings.Contains(body, "<style") || strings.Contains(body, " style=") {
			t.Error("the signup page has inline script or style")
		}
	}
}

// tlsRequest is a request that arrived over TLS, so hsts sets its header.
func tlsRequest(method, path string) *http.Request {
	r := httptest.NewRequest(method, path, nil)
	r.TLS = &tls.ConnectionState{}
	return r
}
