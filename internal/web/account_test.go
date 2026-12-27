package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
	"github.com/bibliobud/bibliobud/internal/realip"
	"golang.org/x/crypto/bcrypt"
)

func wantRedirect(t *testing.T, rec *httptest.ResponseRecorder, location string) {
	t.Helper()
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303; body:\n%s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Location"); got != location {
		t.Fatalf("Location = %q, want %q", got, location)
	}
}

// sessionCookie returns the session cookie rec sets, or nil.
func sessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName {
			return c
		}
	}
	return nil
}

func cookieHeader(token string) map[string]string {
	return map[string]string{"Cookie": auth.CookieName + "=" + token}
}

func TestProtectedPagesRedirect(t *testing.T) {
	e := newTestEnv(t)

	wantRedirect(t, get(t, e.mux, "/", nil), "/login?next=%2F")
	wantRedirect(t, get(t, e.mux, "/settings?tab=a", nil), "/login?next=%2Fsettings%3Ftab%3Da")
	wantRedirect(t, post(t, e.mux, "/settings/password", url.Values{}, nil), "/login?next=%2Fsettings&expired=1")
	wantRedirect(t, get(t, e.mux, "/", cookieHeader(strings.Repeat("0", 64))), "/login?next=%2F")

	// HTMX requests get a 401 and stay on their page, to keep what was typed.
	rec := post(t, e.mux, "/books/1/entry", url.Values{"notes": {"typed"}}, map[string]string{"HX-Request": "true"})
	wantHTML(t, rec, http.StatusUnauthorized)
	if h := rec.Header().Get("HX-Redirect"); h != "" {
		t.Fatalf("HTMX: HX-Redirect %q, want none", h)
	}
}

// TestExpiredFormReturnsToItsPage sends every form that needs a session
// without one, and checks that login explains why and leads back to a page
// that opens.
func TestExpiredFormReturnsToItsPage(t *testing.T) {
	e := newTestEnv(t)
	book := fmt.Sprint(e.insertBook(t, "Dune"))
	fill := strings.NewReplacer("/books/{id}", "/books/"+book, "{source}", "goodreads",
		"{id}", "1", "{copy_id}", "1", "{shelf_id}", "1", "{tag_id}", "1")
	want := map[string]string{
		"/books":                       "/books/new",
		"/books/{id}/entry":            "/books/" + book,
		"/books/{id}/copies/{copy_id}": "/books/" + book,
		"/shelves/{id}/delete":         "/shelves",
		"/tags":                        "/tags",
		"/settings/password":           "/settings",
		"/import/{source}":             "/import",
		"/users":                       "/users",
	}
	opened := map[string]bool{} // log in once for each page: logins are limited
	for _, rt := range e.web.routes() {
		if rt.method != http.MethodPost || rt.access != signedIn && rt.access != ownerOnly {
			continue
		}
		rec := post(t, e.mux, fill.Replace(rt.path), nil, nil)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("%s: status %d, want a redirect", rt.path, rec.Code)
		}
		login := rec.Header().Get("Location")
		wantContains(t, wantHTML(t, get(t, e.mux, login, nil), http.StatusOK), "You've been signed out")

		u, err := url.Parse(login)
		if err != nil || u.Path != "/login" {
			t.Fatalf("%s: redirected to %q, %v", rt.path, login, err)
		}
		next := u.Query().Get("next")
		if w, ok := want[rt.path]; ok && next != w {
			t.Errorf("%s: next = %q, want %q", rt.path, next, w)
		}
		if opened[next] {
			continue
		}
		opened[next] = true
		rec = post(t, e.mux, "/login", url.Values{"login": {e.user.Username}, "password": {authtest.Password}, "next": {next}}, nil)
		wantRedirect(t, rec, next)
		wantHTML(t, get(t, e.mux, next, e.cookie()), http.StatusOK)
	}
	// Opening a page while signed out is not a lost change.
	wantNotContains(t, wantHTML(t, get(t, e.mux, "/login?next=/settings", nil), http.StatusOK), "You've been signed out")
}

func TestLogin(t *testing.T) {
	e := newTestEnv(t)

	body := wantHTML(t, get(t, e.mux, "/login?next=/settings", nil), http.StatusOK)
	wantContains(t, body, `<form class="stack" method="post" action="/login">`,
		`name="next" value="/settings"`, `href="/signup"`, `<a href="/login" aria-current="page">Log in</a>`)
	wantNotContains(t, body, "Logged in as")

	t.Run("wrong password", func(t *testing.T) {
		rec := post(t, e.mux, "/login", url.Values{"login": {e.user.Username}, "password": {"wrong password"}}, nil)
		body := wantHTML(t, rec, http.StatusUnprocessableEntity)
		wantContains(t, body, "Wrong username, email or password.", `value="`+e.user.Username+`"`)
		wantNotContains(t, body, "wrong password")
		if sessionCookie(rec) != nil {
			t.Fatal("failed login set a cookie")
		}
	})

	t.Run("next", func(t *testing.T) {
		for next, want := range map[string]string{
			"":                      "/",
			"/settings":             "/settings",
			"/settings?x=1":         "/settings?x=1",
			"//evil.example":        "/",
			`/\evil.example`:        "/",
			"https://evil.example/": "/",
			"settings":              "/",
		} {
			rec := post(t, e.mux, "/login", url.Values{
				"login": {strings.ToUpper(e.user.Username)}, "password": {authtest.Password}, "next": {next},
			}, nil)
			wantRedirect(t, rec, want)
			c := sessionCookie(rec)
			if c == nil || len(c.Value) != 64 || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure {
				t.Fatalf("next %q: cookie = %+v", next, c)
			}
		}
	})

	t.Run("cookie works and Secure behind https proxy", func(t *testing.T) {
		viaProxy := realip.Proxies{netip.MustParsePrefix("192.0.2.1/32")}.Middleware(e.mux) // httptest's RemoteAddr
		rec := post(t, viaProxy, "/login", url.Values{"login": {e.user.Username}, "password": {authtest.Password}},
			map[string]string{"X-Forwarded-Proto": "https"})
		c := sessionCookie(rec)
		if c == nil || !c.Secure {
			t.Fatalf("cookie = %+v, want Secure", c)
		}
		body := wantHTML(t, get(t, e.mux, "/library", cookieHeader(c.Value)), http.StatusOK)
		wantContains(t, body, "Logged in as <strong>"+e.user.Username)
	})

	t.Run("signed in users skip the form", func(t *testing.T) {
		wantRedirect(t, get(t, e.mux, "/login", e.cookie()), "/")
		wantRedirect(t, get(t, e.mux, "/signup", e.cookie()), "/")
	})
}

func TestLoginBeforeFirstAccount(t *testing.T) {
	db := dbtest.Open(t)
	e := newTestEnvWith(t, db, authtest.NewService(t, db), false)
	wantRedirect(t, get(t, e.mux, "/login", nil), "/signup")
}

func signupForm(username, password string) url.Values {
	return url.Values{"username": {username}, "email": {""}, "password": {password}, "confirm_password": {password}}
}

func TestSignup(t *testing.T) {
	db := dbtest.Open(t)
	svc, err := auth.New(db, auth.Options{Signup: auth.SignupClosed, BcryptCost: bcrypt.MinCost})
	if err != nil {
		t.Fatal(err)
	}
	e := newTestEnvWith(t, db, svc, false)

	// The first account can sign up even though signups are closed.
	body := wantHTML(t, get(t, e.mux, "/signup", nil), http.StatusOK)
	wantContains(t, body, "Create the first account", `action="/signup"`)

	rec := post(t, e.mux, "/signup", url.Values{
		"username": {"ada"}, "email": {"ada@example.com"}, "password": {"long enough"}, "confirm_password": {"different"},
	}, nil)
	body = wantHTML(t, rec, http.StatusUnprocessableEntity)
	wantContains(t, body, "Passwords don&#39;t match.", `value="ada"`, `value="ada@example.com"`)
	wantNotContains(t, body, "long enough")

	rec = post(t, e.mux, "/signup", signupForm("a", "long enough"), nil)
	body = wantHTML(t, rec, http.StatusUnprocessableEntity)
	wantContains(t, body, "Username must be 3 to 32 characters.", `aria-invalid="true"`)

	rec = post(t, e.mux, "/signup", signupForm("ada", "long enough"), nil)
	wantRedirect(t, rec, "/")
	c := sessionCookie(rec)
	if c == nil {
		t.Fatal("signup did not sign in")
	}
	wantContains(t, wantHTML(t, get(t, e.mux, "/library", cookieHeader(c.Value)), http.StatusOK), "Logged in as <strong>ada</strong>")

	// Now closed.
	wantContains(t, wantHTML(t, get(t, e.mux, "/signup", nil), http.StatusForbidden), "Signups are closed")
	wantContains(t, wantHTML(t, post(t, e.mux, "/signup", signupForm("bob", "long enough"), nil), http.StatusForbidden),
		"Signups are closed")
	wantNotContains(t, wantHTML(t, get(t, e.mux, "/login", nil), http.StatusOK), `href="/signup"`)
}

func TestSignupOpen(t *testing.T) {
	e := newTestEnv(t) // open, one user exists
	body := wantHTML(t, get(t, e.mux, "/signup", nil), http.StatusOK)
	wantContains(t, body, "<h1>Sign up</h1>")
	wantRedirect(t, post(t, e.mux, "/signup", signupForm("second", "long enough"), nil), "/")

	body = wantHTML(t, post(t, e.mux, "/signup", signupForm("SECOND", "long enough"), nil), http.StatusUnprocessableEntity)
	wantContains(t, body, "Username is already taken.")
}

func TestLogout(t *testing.T) {
	e := newTestEnv(t)
	rec := post(t, e.mux, "/logout", nil, e.cookie())
	wantRedirect(t, rec, "/login")
	if c := sessionCookie(rec); c == nil || c.MaxAge >= 0 {
		t.Fatalf("cookie = %+v, want it cleared", c)
	}
	// The token is dead server-side too, not just forgotten by the browser.
	wantRedirect(t, get(t, e.mux, "/", e.cookie()), "/login?next=%2F")

	// Logging out without a session still clears the cookie.
	rec = post(t, e.mux, "/logout", nil, nil)
	wantRedirect(t, rec, "/login")
	if sessionCookie(rec) == nil {
		t.Fatal("no cookie cleared")
	}
}

func TestChangePasswordPage(t *testing.T) {
	e := newTestEnv(t)
	_, otherToken := loginAgain(t, e)

	body := wantHTML(t, get(t, e.mux, "/settings", e.cookie()), http.StatusOK)
	wantContains(t, body, "<h1>Settings</h1>", e.user.Username, "None", `action="/settings/password"`,
		`<a href="/settings" aria-current="page">Settings</a>`)

	form := func(cur, next, confirm string) url.Values {
		return url.Values{"current_password": {cur}, "new_password": {next}, "confirm_password": {confirm}}
	}
	body = wantHTML(t, post(t, e.mux, "/settings/password", form("wrong pass", "new password", "new password"), e.cookie()),
		http.StatusUnprocessableEntity)
	wantContains(t, body, "Current password is wrong.")
	body = wantHTML(t, post(t, e.mux, "/settings/password", form(authtest.Password, "new password", "other"), e.cookie()),
		http.StatusUnprocessableEntity)
	wantContains(t, body, "Passwords don&#39;t match.")
	body = wantHTML(t, post(t, e.mux, "/settings/password", form(authtest.Password, "short", "short"), e.cookie()),
		http.StatusUnprocessableEntity)
	wantContains(t, body, "New password must be at least 8 characters.")

	wantRedirect(t, post(t, e.mux, "/settings/password", form(authtest.Password, "new password", "new password"), e.cookie()),
		"/settings?saved=password")
	wantContains(t, wantHTML(t, get(t, e.mux, "/settings?saved=password", e.cookie()), http.StatusOK),
		"Your password was changed.")
	wantRedirect(t, get(t, e.mux, "/", cookieHeader(otherToken)), "/login?next=%2F")

	rec := post(t, e.mux, "/login", url.Values{"login": {e.user.Username}, "password": {"new password"}}, nil)
	wantRedirect(t, rec, "/")
}

// loginAgain signs e's user in on a second device.
func loginAgain(t *testing.T, e *testEnv) (*httptest.ResponseRecorder, string) {
	t.Helper()
	rec := post(t, e.mux, "/login", url.Values{"login": {e.user.Username}, "password": {authtest.Password}}, nil)
	c := sessionCookie(rec)
	if c == nil {
		t.Fatal("login failed")
	}
	return rec, c.Value
}

func TestMethodNotAllowed(t *testing.T) {
	e := newTestEnv(t)
	tests := []struct {
		method, path, allow string
	}{
		{"GET", "/logout", "POST"},
		{"PUT", "/login", "GET, HEAD, POST"},
		{"DELETE", "/", "GET, HEAD"},
		{"POST", "/settings", "GET, HEAD"},
		{"POST", "/static/app.css", "GET, HEAD"},
		{"POST", "/books/new", "GET, HEAD"},
		{"PUT", "/books/1", "GET, HEAD"},
		{"GET", "/shelves/1", "POST"},
		{"DELETE", "/tags", "GET, HEAD, POST"},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			rec := httptest.NewRecorder()
			e.mux.ServeHTTP(rec, req)
			body := wantHTML(t, rec, http.StatusMethodNotAllowed)
			wantContains(t, body, "<h1>Method Not Allowed</h1>")
			if got := rec.Header().Get("Allow"); got != tt.allow {
				t.Fatalf("Allow = %q, want %q", got, tt.allow)
			}
		})
	}
}

// TestPlainHTTPNotice checks the login and signup pages warn when the
// password would cross the network unencrypted, and only then.
func TestPlainHTTPNotice(t *testing.T) {
	e := newTestEnv(t)
	const notice = "This connection isn't encrypted"
	tests := []struct {
		name   string
		remote string
		https  bool
		xfp    string
		xff    string
		want   bool
	}{
		{"plain HTTP from the LAN", "192.0.2.1:1234", false, "", "", true},
		{"plain HTTP over IPv6", "[2001:db8::1]:1234", false, "", "", true},
		{"loopback", "127.0.0.1:1234", false, "", "", false},
		{"IPv6 loopback", "[::1]:1234", false, "", "", false},
		{"IPv4-mapped loopback", "[::ffff:127.0.0.1]:1234", false, "", "", false},
		{"direct TLS", "192.0.2.1:1234", true, "", "", false},
		{"TLS proxy", "127.0.0.1:1234", false, "https", "192.0.2.1", false},
		{"plain-HTTP proxy, remote client", "127.0.0.1:1234", false, "http", "192.0.2.1", true},
		{"plain-HTTP proxy, local client", "127.0.0.1:1234", false, "", "127.0.0.1", false},
		{"untrusted peer forging https", "192.0.2.1:1234", false, "https", "", true},
	}
	h := realip.Proxies{netip.MustParsePrefix("127.0.0.1/32")}.Middleware(e.mux)
	for _, tt := range tests {
		for _, path := range []string{"/login", "/signup"} {
			t.Run(tt.name+" "+path, func(t *testing.T) {
				target := path
				if tt.https {
					target = "https://example.org" + path // sets req.TLS
				}
				req := httptest.NewRequest(http.MethodGet, target, nil)
				req.RemoteAddr = tt.remote
				if tt.xfp != "" {
					req.Header.Set("X-Forwarded-Proto", tt.xfp)
				}
				if tt.xff != "" {
					req.Header.Set("X-Forwarded-For", tt.xff)
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				body := wantHTML(t, rec, http.StatusOK)
				if got := strings.Contains(body, notice); got != tt.want {
					t.Errorf("notice shown = %v, want %v", got, tt.want)
				}
			})
		}
	}
}

// TestLoginRateLimit checks the login page answers 429 with a message
// after repeated wrong passwords, even for the right one.
func TestLoginRateLimit(t *testing.T) {
	e := newTestEnv(t)
	for i := range 20 {
		rec := post(t, e.mux, "/login", url.Values{"login": {e.user.Username}, "password": {"wrong password"}}, nil)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("attempt %d: status %d, want 422", i+1, rec.Code)
		}
	}
	rec := post(t, e.mux, "/login", url.Values{"login": {e.user.Username}, "password": {authtest.Password}}, nil)
	body := wantHTML(t, rec, http.StatusTooManyRequests)
	wantContains(t, body, "Too many attempts. Try again in 30 seconds.")
	if got := rec.Header().Get("Retry-After"); got != "30" {
		t.Errorf("Retry-After = %q, want 30", got)
	}
	if sessionCookie(rec) != nil {
		t.Error("a refused login set a session cookie")
	}
}

func TestChangePasswordRateLimit(t *testing.T) {
	e := newTestEnv(t)
	form := url.Values{"current_password": {"wrong password"}, "new_password": {"another password"}, "confirm_password": {"another password"}}
	for i := range 20 {
		if rec := post(t, e.mux, "/settings/password", form, e.cookie()); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("attempt %d: status %d, want 422", i+1, rec.Code)
		}
	}
	form.Set("current_password", authtest.Password)
	body := wantHTML(t, post(t, e.mux, "/settings/password", form, e.cookie()), http.StatusTooManyRequests)
	wantContains(t, body, "Too many attempts.")
}

func TestTooManyAttempts(t *testing.T) {
	for d, want := range map[time.Duration]string{
		500 * time.Millisecond: "Try again in a second.",
		6 * time.Second:        "Try again in 6 seconds.",
		time.Minute:            "Try again in a minute.",
		61 * time.Second:       "Try again in 2 minutes.",
	} {
		if got := tooManyAttempts(&auth.RateLimitError{RetryAfter: d}); !strings.HasSuffix(got, want) {
			t.Errorf("tooManyAttempts(%v) = %q, want …%q", d, got, want)
		}
	}
}
