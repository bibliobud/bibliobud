package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
	h := newHandler(slog.New(slog.NewTextHandler(io.Discard, nil)), dbtest.Open(t))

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
		{"same-origin POST passes", "POST", "/api/v1/books", "same-origin", http.StatusNotImplemented, "not_implemented"},
		{"non-browser POST passes", "POST", "/api/v1/books", "", http.StatusNotImplemented, "not_implemented"},
		{"cross-site GET passes", "GET", "/api/v1/me", "cross-site", http.StatusNotImplemented, "not_implemented"},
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
