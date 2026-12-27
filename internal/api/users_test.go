package api

import (
	"net/http"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
)

func countUsers(t *testing.T, srv *testServer) int {
	t.Helper()
	var n int
	if err := srv.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Example:
//
//	POST /api/v1/users   {"username": "bob", "email": "bob@example.com", "password": "long enough"}
//	201 {"id":2,"username":"bob","email":"bob@example.com","is_owner":false,"created_at":"…"}
func TestCreateUserAPI(t *testing.T) {
	srv := newServer(t) // srv.token belongs to the first account, the owner

	if me := decodeJSON(t, request(t, srv, "GET", Prefix+"/me", srv.token, "")); me["is_owner"] != true {
		t.Errorf("owner's /me = %v, want is_owner true", me)
	}

	resp := request(t, srv, "POST", Prefix+"/users", srv.token,
		`{"username": "bob", "email": "bob@example.com", "password": "long enough"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status %d, want 201", resp.StatusCode)
	}
	u := decodeJSON(t, resp)
	if u["username"] != "bob" || u["email"] != "bob@example.com" || u["is_owner"] != false || u["id"] == nil || u["created_at"] == nil || len(u) != 5 {
		t.Errorf("user = %v", u)
	}

	// The new user can log in, and can't add users.
	resp = request(t, srv, "POST", Prefix+"/session", "", `{"login": "bob", "password": "long enough"}`)
	token, _ := decodeJSON(t, resp)["token"].(string)
	if me := decodeJSON(t, request(t, srv, "GET", Prefix+"/me", token, "")); me["is_owner"] != false {
		t.Errorf("bob's /me = %v, want is_owner false", me)
	}
	wantError(t, request(t, srv, "POST", Prefix+"/users", token,
		`{"username": "carol", "password": "long enough"}`), http.StatusForbidden, "owner_only")

	for _, tt := range []struct {
		body   string
		status int
		code   string
	}{
		{`{"username": "BOB", "password": "long enough"}`, 409, "user_exists"},
		{`{"username": "carol", "email": "Bob@example.com", "password": "long enough"}`, 409, "user_exists"},
		{`{"username": "carol", "password": "short"}`, 422, "invalid_field"},
		{`{"username": "carol"}`, 422, "invalid_field"},
		{`{}`, 422, "invalid_field"},
		{`{"username": "carol", "password": "long enough", "is_owner": true}`, 400, "invalid_json"},
	} {
		wantError(t, request(t, srv, "POST", Prefix+"/users", srv.token, tt.body), tt.status, tt.code)
	}
	if n := countUsers(t, srv); n != 2 {
		t.Errorf("%d users, want 2", n)
	}
}

func TestCreateUserAPIRefused(t *testing.T) {
	srv := newServer(t)
	_, ordinary := authtest.Login(t, srv.db)
	const body = `{"username": "bob", "password": "long enough"}`

	wantUnauthorized(t, request(t, srv, "POST", Prefix+"/users", "", body))
	wantError(t, request(t, srv, "POST", Prefix+"/users", ordinary, body), http.StatusForbidden, "owner_only")
	// The role is checked before the body is read.
	wantError(t, request(t, srv, "POST", Prefix+"/users", ordinary, "not json"), http.StatusForbidden, "owner_only")

	// The owner's own session, once it has expired or logged out.
	if _, err := srv.db.ExecContext(t.Context(), `UPDATE sessions SET expires_at = created_at`); err != nil {
		t.Fatal(err)
	}
	wantUnauthorized(t, request(t, srv, "POST", Prefix+"/users", srv.token, body))
	if _, err := srv.db.ExecContext(t.Context(), `DELETE FROM sessions`); err != nil { // what logout does
		t.Fatal(err)
	}
	wantUnauthorized(t, request(t, srv, "POST", Prefix+"/users", srv.token, body))

	if n := countUsers(t, srv); n != 2 {
		t.Errorf("%d users, want 2: a refused request added one", n)
	}
}
