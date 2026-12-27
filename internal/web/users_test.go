package web

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
)

func (e *testEnv) countUsers(t *testing.T) int {
	t.Helper()
	var n int
	if err := e.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAddUser(t *testing.T) {
	e := newTestEnv(t) // e.user signed up first, so owns the server

	wantContains(t, wantHTML(t, get(t, e.mux, "/settings", e.cookie()), http.StatusOK), `href="/users"`)
	wantContains(t, wantHTML(t, get(t, e.mux, "/users", e.cookie()), http.StatusOK), `action="/users"`)

	form := signupForm("bob", "long enough")
	form.Set("is_owner", "true") // not a field: ignored
	rec := post(t, e.mux, "/users", form, e.cookie())
	wantRedirect(t, rec, "/users?notice=added")
	if sessionCookie(rec) != nil {
		t.Error("adding a user changed the owner's session")
	}
	wantContains(t, wantHTML(t, get(t, e.mux, "/users?notice=added", e.cookie()), http.StatusOK), "The user was added.")

	// The new user can log in, and is an ordinary user.
	rec = post(t, e.mux, "/login", url.Values{"login": {"bob"}, "password": {"long enough"}}, nil)
	wantRedirect(t, rec, "/")
	bob := cookieHeader(sessionCookie(rec).Value)
	wantHTML(t, get(t, e.mux, "/users", bob), http.StatusForbidden)
}

func TestAddUserErrors(t *testing.T) {
	e := newTestEnv(t)
	mismatch := signupForm("bob", "long enough")
	mismatch.Set("confirm_password", "different")
	for _, tt := range []struct {
		form url.Values
		want string
	}{
		{mismatch, "Passwords don&#39;t match."},
		{signupForm("bob", "short"), "Password must be at least 8 characters."},
		{signupForm("b", "long enough"), "Username must be 3 to 32 characters."},
		{signupForm(e.user.Username, "long enough"), "Username is already taken."},
	} {
		body := wantHTML(t, post(t, e.mux, "/users", tt.form, e.cookie()), http.StatusUnprocessableEntity)
		wantContains(t, body, tt.want, `value="`+tt.form.Get("username")+`"`)
		wantNotContains(t, body, `value="`+tt.form.Get("password")+`"`)
	}
	if n := e.countUsers(t); n != 1 {
		t.Errorf("%d users, want 1", n)
	}
}

func TestAddUserRefused(t *testing.T) {
	e := newTestEnv(t)
	_, ordinary := authtest.Login(t, e.db)
	_, expired := loginAgain(t, e)
	_, loggedOut := loginAgain(t, e)
	post(t, e.mux, "/logout", nil, cookieHeader(loggedOut))

	bob := signupForm("bob", "long enough")
	bob.Set("is_owner", "true")

	rec := get(t, e.mux, "/users", cookieHeader(ordinary))
	wantNotContains(t, wantHTML(t, rec, http.StatusForbidden), `action="/users"`)
	wantHTML(t, post(t, e.mux, "/users", bob, cookieHeader(ordinary)), http.StatusForbidden)
	wantNotContains(t, wantHTML(t, get(t, e.mux, "/settings", cookieHeader(ordinary)), http.StatusOK), `href="/users"`)

	// Expire every session but the ordinary user's: the owner's own.
	if _, err := e.db.ExecContext(t.Context(),
		`UPDATE sessions SET expires_at = created_at WHERE user_id = $1`, e.user.ID); err != nil {
		t.Fatal(err)
	}
	for name, header := range map[string]map[string]string{
		"signed out": nil, "expired": cookieHeader(expired), "logged out": cookieHeader(loggedOut),
	} {
		t.Run(name, func(t *testing.T) {
			wantRedirect(t, get(t, e.mux, "/users", header), "/login?next=%2Fusers")
			wantRedirect(t, post(t, e.mux, "/users", bob, header), "/login?next=%2Fusers&expired=1")
		})
	}
	if n := e.countUsers(t); n != 2 {
		t.Errorf("%d users, want 2: a refused request added one", n)
	}
}

// TestOwnerFlagNotSettable checks that neither signup nor an import can
// make someone the owner.
func TestOwnerFlagNotSettable(t *testing.T) {
	e := newTestEnv(t)
	form := signupForm("bob", "long enough")
	form.Set("is_owner", "true")
	rec := post(t, e.mux, "/signup", form, nil)
	wantRedirect(t, rec, "/")

	e.token = sessionCookie(rec).Value // Bob
	wantHTML(t, e.postImport(t, "goodreads", "file",
		"Book Id,Title,Author,ISBN,ISBN13,My Rating,Exclusive Shelf,is_owner\n1,Dune,Frank Herbert,,,5,read,true\n"), http.StatusOK)
	wantHTML(t, get(t, e.mux, "/users", e.cookie()), http.StatusForbidden)
}
