package auth

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/db/dbtest"
	"github.com/bibliobud/bibliobud/internal/realip"
	"golang.org/x/crypto/bcrypt"
)

const pw = "correct horse"

func newService(t *testing.T, db *sql.DB, signup string) *Service {
	t.Helper()
	s, err := New(db, Options{Signup: signup, BcryptCost: bcrypt.MinCost})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mustSignup(t *testing.T, s *Service, username, email string) User {
	t.Helper()
	u, err := s.Signup(t.Context(), username, email, pw)
	if err != nil {
		t.Fatalf("Signup(%q, %q): %v", username, email, err)
	}
	return u
}

func wantField(t *testing.T, err error, field string) {
	t.Helper()
	var verr *ValidationError
	if !errors.As(err, &verr) || verr.Field != field {
		t.Fatalf("err = %v, want a ValidationError for %q", err, field)
	}
}

func TestNewRejectsBadOptions(t *testing.T) {
	db := dbtest.Open(t)
	if _, err := New(db, Options{Signup: "maybe"}); err == nil {
		t.Error("signup mode \"maybe\" accepted")
	}
	if _, err := New(db, Options{Signup: SignupOpen, BcryptCost: 99}); err == nil {
		t.Error("bcrypt cost 99 accepted")
	}
	for _, d := range []time.Duration{-time.Hour, time.Second} {
		if _, err := New(db, Options{Signup: SignupOpen, SessionLifetime: d}); err == nil {
			t.Errorf("session lifetime %v accepted", d)
		}
	}
}

func TestSignupRules(t *testing.T) {
	t.Run("closed: first account only", func(t *testing.T) {
		s := newService(t, dbtest.Open(t), SignupClosed)
		ok, err := s.SignupAllowed(t.Context())
		if err != nil || !ok {
			t.Fatalf("SignupAllowed before any user = %v, %v; want true", ok, err)
		}
		mustSignup(t, s, "first", "")
		if _, err := s.Signup(t.Context(), "second", "", pw); !errors.Is(err, ErrSignupClosed) {
			t.Fatalf("second signup err = %v, want ErrSignupClosed", err)
		}
		if ok, _ := s.SignupAllowed(t.Context()); ok {
			t.Fatal("SignupAllowed after first user = true")
		}
	})

	t.Run("open: anyone", func(t *testing.T) {
		s := newService(t, dbtest.Open(t), SignupOpen)
		mustSignup(t, s, "first", "")
		mustSignup(t, s, "second", "")
		if ok, _ := s.SignupAllowed(t.Context()); !ok {
			t.Fatal("SignupAllowed with open signups = false")
		}
	})

	t.Run("closed: concurrent first signups, one wins", func(t *testing.T) {
		s := newService(t, dbtest.Open(t), SignupClosed)
		const n = 8
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			wg.Go(func() {
				_, errs[i] = s.Signup(context.Background(), "racer"+string(rune('a'+i)), "", pw)
			})
		}
		wg.Wait()
		won := 0
		for _, err := range errs {
			switch {
			case err == nil:
				won++
			case errors.Is(err, ErrSignupClosed):
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}
		if won != 1 {
			t.Fatalf("%d signups succeeded, want exactly 1", won)
		}
	})
}

func TestSignupValues(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	u := mustSignup(t, s, "  Ada.L_1-x ", " Ada@Example.com ")
	if u.Username != "Ada.L_1-x" || u.Email != "Ada@Example.com" || u.ID == 0 || u.CreatedAt.IsZero() {
		t.Fatalf("user = %+v", u)
	}

	// Unique ignoring case.
	_, err := s.Signup(t.Context(), "ADA.l_1-X", "", pw)
	wantField(t, err, "username")
	_, err = s.Signup(t.Context(), "other", "ada@EXAMPLE.com", pw)
	wantField(t, err, "email")

	// No email is NULL, so any number of users can have none.
	mustSignup(t, s, "noemail1", "")
	mustSignup(t, s, "noemail2", "   ")
	var nulls int
	if err := s.db.QueryRow(`SELECT count(*) FROM users WHERE email IS NULL`).Scan(&nulls); err != nil {
		t.Fatal(err)
	}
	if nulls != 2 {
		t.Fatalf("%d users with NULL email, want 2", nulls)
	}

	bad := []struct {
		username, email, password, field string
	}{
		{"ab", "", pw, "username"},
		{strings.Repeat("a", 33), "", pw, "username"},
		{"has space", "", pw, "username"},
		{"at@sign", "", pw, "username"},
		{"ünïcode", "", pw, "username"},
		{"okname", "not-an-email", pw, "email"},
		{"okname", "Ada <ada@example.com>", pw, "email"},
		{"okname", "", "short", "password"},
		{"okname", "", "äöüäöüä", "password"}, // 7 characters, 14 bytes
		{"okname", "", strings.Repeat("x", 73), "password"},
	}
	for _, tt := range bad {
		_, err := s.Signup(t.Context(), tt.username, tt.email, tt.password)
		wantField(t, err, tt.field)
		_, err = s.CreateUser(t.Context(), tt.username, tt.email, tt.password)
		wantField(t, err, tt.field)
	}
	// Exactly 72 bytes and 8 multi-byte characters are fine.
	mustSignupPW(t, s, "seventytwo", strings.Repeat("x", 72))
	mustSignupPW(t, s, "umlauts", "äöüäöüäö")
}

// ownerNames returns the usernames of every owner in the database.
func ownerNames(t *testing.T, s *Service) []string {
	t.Helper()
	rows, err := s.db.QueryContext(t.Context(), `SELECT username FROM users WHERE is_owner`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return names
}

func TestOwnerIsFirstAccount(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	if u := mustSignup(t, s, "first", ""); !u.IsOwner {
		t.Error("the first account is not the owner")
	}
	if u := mustSignup(t, s, "second", ""); u.IsOwner {
		t.Error("the second account is an owner")
	}
	u, err := s.CreateUser(t.Context(), "third", "", pw)
	if err != nil {
		t.Fatal(err)
	}
	if u.IsOwner {
		t.Error("a user the owner added is an owner")
	}
	if got := ownerNames(t, s); len(got) != 1 || got[0] != "first" {
		t.Errorf("owners = %v, want [first]", got)
	}
	// Login reads the flag back from the database.
	for name, want := range map[string]bool{"first": true, "second": false, "third": false} {
		if u, err := s.Login(t.Context(), name, pw, ""); err != nil || u.IsOwner != want {
			t.Errorf("Login(%s): IsOwner = %v, %v; want %v", name, u.IsOwner, err, want)
		}
	}
}

// TestConcurrentFirstSignupsOneOwner checks that several first signups at
// once give one owner, even with signups open, when all of them succeed.
func TestConcurrentFirstSignupsOneOwner(t *testing.T) {
	for _, mode := range []string{SignupOpen, SignupClosed} {
		t.Run(mode, func(t *testing.T) {
			s := newService(t, dbtest.Open(t), mode)
			var wg sync.WaitGroup
			for i := range 8 {
				wg.Go(func() {
					_, err := s.Signup(context.Background(), "racer"+string(rune('a'+i)), "", pw)
					if err != nil && !errors.Is(err, ErrSignupClosed) {
						t.Errorf("unexpected error: %v", err)
					}
				})
			}
			wg.Wait()
			if got := ownerNames(t, s); len(got) != 1 {
				t.Fatalf("owners = %v, want exactly one", got)
			}
		})
	}
}

// TestOwnerMoves checks that moving the role in the database (see
// "Users" in docs/self-hosting.md) applies to sessions already open.
func TestOwnerMoves(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	ada, bob := mustSignup(t, s, "ada", ""), mustSignup(t, s, "bob", "")
	adas, _, _ := s.CreateSession(t.Context(), ada.ID)
	bobs, _, _ := s.CreateSession(t.Context(), bob.ID)
	if _, err := s.db.ExecContext(t.Context(), `
UPDATE users SET is_owner = FALSE;
UPDATE users SET is_owner = TRUE WHERE username = 'bob'`); err != nil {
		t.Fatal(err)
	}
	if u, ok, _ := do(s, bearer(adas)); !ok || u.IsOwner {
		t.Errorf("ada's session: ok=%v, IsOwner=%v; want signed in, not owner", ok, u.IsOwner)
	}
	if u, ok, _ := do(s, bearer(bobs)); !ok || !u.IsOwner {
		t.Errorf("bob's session: ok=%v, IsOwner=%v; want signed in as owner", ok, u.IsOwner)
	}
}

func TestCreateUser(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupClosed)
	mustSignup(t, s, "ada", "ada@example.com")
	u, err := s.CreateUser(t.Context(), " bob ", " bob@example.com ", pw)
	if err != nil {
		t.Fatal(err)
	}
	if u.Username != "bob" || u.Email != "bob@example.com" {
		t.Errorf("user = %+v, want trimmed values", u)
	}
	for _, tt := range []struct{ username, email, field string }{
		{"ADA", "", "username"},
		{"carol", "Ada@Example.com", "email"},
	} {
		_, err := s.CreateUser(t.Context(), tt.username, tt.email, pw)
		wantField(t, err, tt.field)
		var verr *ValidationError
		if errors.As(err, &verr) && !verr.Taken {
			t.Errorf("%s %s: Taken is false", tt.username, tt.email)
		}
	}
	// Adding users doesn't open signups.
	if _, err := s.Signup(t.Context(), "dave", "", pw); !errors.Is(err, ErrSignupClosed) {
		t.Errorf("signup err = %v, want ErrSignupClosed", err)
	}
}

func mustSignupPW(t *testing.T, s *Service, username, password string) {
	t.Helper()
	if _, err := s.Signup(t.Context(), username, "", password); err != nil {
		t.Fatalf("Signup(%q) with a valid password: %v", username, err)
	}
}

func TestLogin(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	want := mustSignup(t, s, "Ada", "ada@example.com")
	mustSignup(t, s, "noemail", "")

	for _, login := range []string{"Ada", "ada", "ADA", " ada ", "ada@example.com", "ADA@Example.COM"} {
		u, err := s.Login(t.Context(), login, pw, "")
		if err != nil {
			t.Fatalf("Login(%q): %v", login, err)
		}
		if u != want {
			t.Fatalf("Login(%q) = %+v, want %+v", login, u, want)
		}
	}
	for _, tt := range []struct{ login, password string }{
		{"ada", "wrong password"},
		{"ada", ""},
		{"nobody", pw},
		{"nobody@example.com", pw},
		{"", pw},
	} {
		if _, err := s.Login(t.Context(), tt.login, tt.password, ""); !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("Login(%q, %q) err = %v, want ErrInvalidCredentials", tt.login, tt.password, err)
		}
	}
}

// do runs r through the middleware and returns the user it found and the
// response.
func do(s *Service, r *http.Request) (User, bool, *httptest.ResponseRecorder) {
	var (
		u  User
		ok bool
	)
	h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok = UserFrom(r.Context())
	}), func(w http.ResponseWriter, r *http.Request, err error) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return u, ok, rec
}

func bearer(token string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	return r
}

func withCookie(token string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: CookieName, Value: token})
	return r
}

func TestSessions(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	ada := mustSignup(t, s, "ada", "")

	token, expires, err := s.CreateSession(t.Context(), ada.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(token) != 64 {
		t.Fatalf("token %q is not 64 hex characters", token)
	}
	if d := time.Until(expires); d < DefaultSessionLifetime-time.Minute || d > DefaultSessionLifetime {
		t.Fatalf("expires in %v, want about %v", d, DefaultSessionLifetime)
	}

	// Only the hash is stored.
	var stored string
	if err := s.db.QueryRow(`SELECT token_hash FROM sessions`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == token || stored != hashToken(token) {
		t.Fatalf("stored %q, want the SHA-256 of the token", stored)
	}

	t.Run("bearer and cookie", func(t *testing.T) {
		for name, r := range map[string]*http.Request{
			"bearer":           bearer(token),
			"lowercase scheme": func() *http.Request { r := bearer(token); r.Header.Set("Authorization", "bearer "+token); return r }(),
			"cookie":           withCookie(token),
		} {
			u, ok, _ := do(s, r)
			if !ok || u != ada {
				t.Errorf("%s: user = %+v, %v; want ada", name, u, ok)
			}
		}
	})

	t.Run("bearer wins over cookie", func(t *testing.T) {
		r := bearer(strings.Repeat("0", 64))
		r.AddCookie(&http.Cookie{Name: CookieName, Value: token})
		if _, ok, _ := do(s, r); ok {
			t.Fatal("a bad bearer token fell back to the cookie")
		}
	})

	t.Run("bad tokens", func(t *testing.T) {
		for _, r := range []*http.Request{
			httptest.NewRequest("GET", "/", nil),
			bearer(""),
			bearer("nope"),
			bearer(strings.ToUpper(token)),
			bearer(strings.Repeat("a", 64)),
			withCookie("garbage"),
			func() *http.Request {
				r := httptest.NewRequest("GET", "/", nil)
				r.Header.Set("Authorization", "Basic "+token)
				return r
			}(),
		} {
			if u, ok, rec := do(s, r); ok || rec.Code != http.StatusOK {
				t.Errorf("request %v: user %+v, status %d; want no user and the handler called", r.Header, u, rec.Code)
			}
		}
	})

	t.Run("expired", func(t *testing.T) {
		tok, _, err := s.CreateSession(t.Context(), ada.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE sessions SET expires_at = $1 WHERE token_hash = $2`,
			time.Now().Add(-time.Second).UTC(), hashToken(tok)); err != nil {
			t.Fatal(err)
		}
		if _, ok, _ := do(s, bearer(tok)); ok {
			t.Fatal("expired session accepted")
		}
		// The next login cleans it up.
		if _, _, err := s.CreateSession(t.Context(), ada.ID); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM sessions WHERE token_hash = $1`, hashToken(tok)).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatal("expired session not deleted by the next login")
		}
	})

	t.Run("logout", func(t *testing.T) {
		tok, _, err := s.CreateSession(t.Context(), ada.ID)
		if err != nil {
			t.Fatal(err)
		}
		h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := s.Logout(r.Context()); err != nil {
				t.Error(err)
			}
		}), nil)
		h.ServeHTTP(httptest.NewRecorder(), bearer(tok))
		if _, ok, _ := do(s, bearer(tok)); ok {
			t.Fatal("session still works after logout")
		}
		if _, ok, _ := do(s, bearer(token)); !ok {
			t.Fatal("logout ended another session")
		}
		// Without a session there is nothing to do.
		if err := s.Logout(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSessionRenewal(t *testing.T) {
	const lifetime = 2 * time.Hour
	s, err := New(dbtest.Open(t), Options{Signup: SignupOpen, BcryptCost: bcrypt.MinCost, SessionLifetime: lifetime})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	s.now = func() time.Time { return start }
	ada := mustSignup(t, s, "ada", "")
	token, expires, err := s.CreateSession(t.Context(), ada.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := expires.Sub(start); got != lifetime {
		t.Fatalf("new session lasts %v, want %v", got, lifetime)
	}

	// 30 minutes in, more than half the lifetime is left: no renewal,
	// no cookie.
	s.now = func() time.Time { return start.Add(30 * time.Minute) }
	if _, ok, rec := do(s, withCookie(token)); !ok || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("early use: ok=%v, cookies %v; want no Set-Cookie", ok, rec.Result().Cookies())
	}

	// 90 minutes in, less than half is left: renewed to a full lifetime.
	later := start.Add(90 * time.Minute)
	s.now = func() time.Time { return later }
	_, ok, rec := do(s, withCookie(token))
	if !ok {
		t.Fatal("session not accepted after 90 minutes")
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Value != token || cookies[0].MaxAge < int((lifetime-time.Minute).Seconds()) {
		t.Fatalf("renewal cookies = %v, want the token again with a full lifetime", cookies)
	}
	var stored time.Time
	if err := s.db.QueryRow(`SELECT expires_at FROM sessions WHERE token_hash = $1`, hashToken(token)).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !stored.Equal(later.Add(lifetime)) || !stored.After(expires) {
		t.Fatalf("expires_at = %v, want %v", stored, later.Add(lifetime))
	}

	// A bearer session is renewed too, but gets no cookie.
	last := later.Add(lifetime - time.Minute)
	s.now = func() time.Time { return last }
	if _, ok, rec := do(s, bearer(token)); !ok || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("bearer renewal: ok=%v, cookies %v", ok, rec.Result().Cookies())
	}

	// Idle for a whole lifetime: expired.
	s.now = func() time.Time { return last.Add(lifetime) }
	if _, ok, _ := do(s, bearer(token)); ok {
		t.Fatal("session still works after a full lifetime idle")
	}
}

func TestMiddlewareDBError(t *testing.T) {
	db := dbtest.Open(t)
	s := newService(t, db, SignupOpen)
	ada := mustSignup(t, s, "ada", "")
	token, _, err := s.CreateSession(t.Context(), ada.ID)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, ok, rec := do(s, bearer(token)); ok || rec.Code != http.StatusInternalServerError {
		t.Fatalf("closed database: ok=%v status=%d; want onError's 500", ok, rec.Code)
	}
}

func TestChangePassword(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	ada := mustSignup(t, s, "ada", "")
	current, _, _ := s.CreateSession(t.Context(), ada.ID)
	other, _, _ := s.CreateSession(t.Context(), ada.ID)
	bob := mustSignup(t, s, "bob", "")
	bobs, _, _ := s.CreateSession(t.Context(), bob.ID)

	change := func(cur, next string) error {
		var err error
		h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			err = s.ChangePassword(r.Context(), cur, next)
		}), nil)
		h.ServeHTTP(httptest.NewRecorder(), bearer(current))
		return err
	}

	wantField(t, change("wrong", "a new password"), "current_password")
	wantField(t, change(pw, "short"), "new_password")
	if err := change(pw, "a new password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(t.Context(), "ada", pw, ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("old password still works")
	}
	if _, err := s.Login(t.Context(), "ada", "a new password", ""); err != nil {
		t.Fatalf("new password: %v", err)
	}
	for name, tt := range map[string]struct {
		token string
		want  bool
	}{
		"current session": {current, true},
		"other session":   {other, false},
		"another user":    {bobs, true},
	} {
		if _, ok, _ := do(s, bearer(tt.token)); ok != tt.want {
			t.Errorf("%s: signed in = %v, want %v", name, ok, tt.want)
		}
	}

	if err := s.ChangePassword(t.Context(), pw, "whatever123"); err == nil {
		t.Fatal("ChangePassword without a signed-in user succeeded")
	}
}

func TestCookie(t *testing.T) {
	tests := []struct {
		name    string
		trusted bool // the peer is a trusted proxy
		tls     bool
		xfp     string
		secure  bool
	}{
		{"plain http", false, false, "", false},
		{"direct https", false, true, "", true},
		{"proxy https", true, false, "https", true},
		{"proxy HTTPS", true, false, "HTTPS", true},
		{"proxy chain", true, false, "https, http", true},
		{"proxy http", true, false, "http", false},
		{"proxy junk", true, false, "httpsx", false},
		{"untrusted peer forging https", false, false, "https", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/login", nil)
			if tt.tls {
				r.TLS = &tls.ConnectionState{}
			}
			if tt.xfp != "" {
				r.Header.Set("X-Forwarded-Proto", tt.xfp)
			}
			if tt.trusted {
				r = throughProxies(r, "192.0.2.1") // httptest's RemoteAddr
			}
			rec := httptest.NewRecorder()
			SetCookie(rec, r, "tok", time.Now().Add(time.Hour))
			ClearCookie(rec, r)
			cookies := rec.Result().Cookies()
			if len(cookies) != 2 {
				t.Fatalf("got %d cookies", len(cookies))
			}
			set, clear := cookies[0], cookies[1]
			if set.Name != CookieName || set.Value != "tok" || set.Path != "/" || !set.HttpOnly ||
				set.SameSite != http.SameSiteLaxMode || set.Secure != tt.secure || set.MaxAge <= 0 {
				t.Errorf("set cookie = %+v", set)
			}
			if clear.Name != CookieName || clear.Value != "" || clear.MaxAge >= 0 || clear.Secure != tt.secure {
				t.Errorf("clear cookie = %+v", clear)
			}
		})
	}
}

// throughProxies returns r as handlers see it behind realip.Middleware
// trusting proxies (as for --trusted-proxies).
func throughProxies(r *http.Request, proxies string) *http.Request {
	ps, err := realip.ParseProxies(proxies)
	if err != nil {
		panic(err)
	}
	var out *http.Request
	ps.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { out = r })).ServeHTTP(nil, r)
	return out
}
