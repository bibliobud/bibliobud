// Package authtest helps tests make signed-in requests.
//
//	svc := authtest.NewService(t, db)        // pass to api.New / web.New
//	user, token := authtest.Login(t, db)     // a fresh user and session
//	authtest.Authorize(req, token)           // as an API client
//	authtest.AddCookie(req, token)           // as a browser
package authtest

import (
	"database/sql"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth"
	"golang.org/x/crypto/bcrypt"
)

// Password is the password of every user Login creates.
const Password = "correct horse battery"

// NewService returns an auth.Service on db with signups open and the
// cheapest bcrypt cost, so tests stay fast.
func NewService(t testing.TB, db *sql.DB) *auth.Service {
	t.Helper()
	svc, err := auth.New(db, auth.Options{Signup: auth.SignupOpen, BcryptCost: bcrypt.MinCost})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

var userSeq atomic.Int64

// Login creates a new user (username "userN", no email, password
// Password) and a session for them, and returns the user and the session
// token. Call it again for a second, separate user.
func Login(t testing.TB, db *sql.DB) (auth.User, string) {
	t.Helper()
	svc := NewService(t, db)
	u, err := svc.Signup(t.Context(), fmt.Sprintf("user%d", userSeq.Add(1)), "", Password)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := svc.CreateSession(t.Context(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return u, token
}

// Authorize makes req carry token as an API client does.
func Authorize(req *http.Request, token string) {
	req.Header.Set("Authorization", "Bearer "+token)
}

// AddCookie makes req carry token as a browser does.
func AddCookie(req *http.Request, token string) {
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
}
