package api

import (
	"database/sql"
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
	"github.com/bibliobud/bibliobud/internal/library"
)

type testServer struct {
	*httptest.Server
	db    *sql.DB
	ol    *bookstest.OpenLibrary // the fake Open Library the books service uses
	token string                 // a signed-in user's bearer token
}

func newServer(t *testing.T) *testServer {
	t.Helper()
	db := dbtest.Open(t)
	booksSvc, ol := bookstest.NewService(t, db)
	mux := http.NewServeMux()
	a := New(slog.New(slog.NewTextHandler(io.Discard, nil)), authtest.NewService(t, db), booksSvc, library.New(db))
	a.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	_, token := authtest.Login(t, db)
	return &testServer{Server: srv, db: db, ol: ol, token: token}
}

// request sends a request with an optional JSON body, signed in with
// token unless it is "".
func request(t *testing.T, srv *testServer, method, path, token, body string) *http.Response {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, srv.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		authtest.Authorize(req, token)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// do sends a signed-in request without a body and decodes an error body.
func do(t *testing.T, srv *testServer, method, path string) (*http.Response, errorBody) {
	t.Helper()
	resp := request(t, srv, method, path, srv.token, "")
	return resp, decodeError(t, resp)
}

func decodeError(t *testing.T, resp *http.Response) errorBody {
	t.Helper()
	var body errorBody
	if resp.Header.Get("Content-Type") == "application/json; charset=utf-8" {
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
	}
	return body
}

// TestRoutes covers every unimplemented route in docs/design.md: signed
// in, it answers 501 not_implemented; signed out, 401 unauthorized.
func TestRoutes(t *testing.T) {
	routes := []struct{ method, path string }{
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

			resp = request(t, srv, rt.method, Prefix+rt.path, "", "")
			wantUnauthorized(t, resp)
		})
	}
}

func wantUnauthorized(t *testing.T, resp *http.Response) {
	t.Helper()
	body := decodeError(t, resp)
	if resp.StatusCode != http.StatusUnauthorized || body.Error.Code != "unauthorized" {
		t.Fatalf("status %d, code %q; want 401 unauthorized", resp.StatusCode, body.Error.Code)
	}
	if !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("WWW-Authenticate = %q, want Bearer", resp.Header.Get("WWW-Authenticate"))
	}
}

func TestSessionAPI(t *testing.T) {
	srv := newServer(t)
	svc := authtest.NewService(t, srv.db)
	ada, err := svc.Signup(t.Context(), "Ada", "ada@example.com", "a long password")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("bad requests", func(t *testing.T) {
		for _, body := range []string{
			"not json", `[]`, `{"login": "ada", "password": "x"} {}`,
			`{"login": "ada", "password": "a long password", "otp": 1}`,
		} {
			wantError(t, request(t, srv, "POST", Prefix+"/session", "", body), 400, "invalid_json")
		}
		for _, body := range []string{"", `{}`, `{"login": "ada"}`, `{"password": "x"}`} {
			wantError(t, request(t, srv, "POST", Prefix+"/session", "", body), 422, "invalid_field")
		}
		big := `{"login": "` + strings.Repeat("x", maxJSONBody) + `"}`
		wantError(t, request(t, srv, "POST", Prefix+"/session", "", big), 413, "request_too_large")
	})

	t.Run("wrong password", func(t *testing.T) {
		resp := request(t, srv, "POST", Prefix+"/session", "", `{"login": "ada", "password": "nope nope"}`)
		if b := decodeError(t, resp); resp.StatusCode != 401 || b.Error.Code != "invalid_credentials" {
			t.Fatalf("status %d, code %q; want 401 invalid_credentials", resp.StatusCode, b.Error.Code)
		}
	})

	// Log in by email in another case, use the token, log out.
	resp := request(t, srv, "POST", Prefix+"/session", "", `{"login": "ADA@example.com", "password": "a long password"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("login status = %d, want 201", resp.StatusCode)
	}
	if len(resp.Cookies()) != 0 {
		t.Errorf("API login set cookies: %v", resp.Cookies())
	}
	var created struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
		User      struct {
			ID       int64   `json:"id"`
			Username string  `json:"username"`
			Email    *string `json:"email"`
		} `json:"user"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if len(created.Token) != 64 || created.ExpiresAt == "" || created.User.ID != ada.ID ||
		created.User.Username != "Ada" || created.User.Email == nil || *created.User.Email != "ada@example.com" {
		t.Fatalf("response = %+v", created)
	}

	resp = request(t, srv, "GET", Prefix+"/me", created.Token, "")
	var me map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&me); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || me["username"] != "Ada" || me["email"] != "ada@example.com" || me["created_at"] == nil {
		t.Fatalf("GET /me: status %d, body %v", resp.StatusCode, me)
	}
	if _, ok := me["password_hash"]; ok {
		t.Fatal("GET /me leaks the password hash")
	}

	resp = request(t, srv, "DELETE", Prefix+"/session", created.Token, "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE /session status = %d, want 204", resp.StatusCode)
	}
	wantUnauthorized(t, request(t, srv, "GET", Prefix+"/me", created.Token, ""))
	wantUnauthorized(t, request(t, srv, "DELETE", Prefix+"/session", created.Token, ""))

	// Other sessions are untouched.
	if resp := request(t, srv, "GET", Prefix+"/me", srv.token, ""); resp.StatusCode != 200 {
		t.Fatalf("other user's session: status %d", resp.StatusCode)
	}
}

func TestMeNullEmailAndCookie(t *testing.T) {
	srv := newServer(t)
	req, _ := http.NewRequest("GET", srv.URL+Prefix+"/me", nil)
	authtest.AddCookie(req, srv.token)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var me map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&me); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("cookie auth: status %d", resp.StatusCode)
	}
	if v, ok := me["email"]; !ok || v != nil {
		t.Fatalf("email = %v (present %v), want null", v, ok)
	}
	wantUnauthorized(t, request(t, srv, "GET", Prefix+"/me", strings.Repeat("0", 64), ""))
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

// TestCreateSessionRateLimit checks that repeated wrong passwords for one
// login end in 429 too_many_attempts with Retry-After, and that the
// password is then not checked.
func TestCreateSessionRateLimit(t *testing.T) {
	srv := newServer(t)
	for i := range 20 {
		resp := request(t, srv, "POST", Prefix+"/session", "", `{"login": "nobody", "password": "wrong password"}`)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status %d, want 401", i+1, resp.StatusCode)
		}
	}
	resp := request(t, srv, "POST", Prefix+"/session", "", `{"login": "nobody", "password": "wrong password"}`)
	if got := resp.Header.Get("Retry-After"); got != "30" {
		t.Errorf("Retry-After = %q, want 30", got)
	}
	wantError(t, resp, http.StatusTooManyRequests, "too_many_attempts")
}
