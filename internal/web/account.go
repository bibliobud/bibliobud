package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/realip"
)

// maxFormBody bounds the body of a POSTed form.
const maxFormBody = 64 << 10

// fieldErrors maps a form field name to its message. The key "" is for
// messages about the whole form.
type fieldErrors map[string]string

type loginData struct {
	Login         string
	Next          string
	Expired       bool        // a form was sent after the session ended
	Error         string      // wrong credentials; shown above the form
	Errors        fieldErrors // always empty; the field template wants one
	SignupAllowed bool
	PlainHTTP     bool // see plainHTTP
}

type signupData struct {
	Username  string
	Email     string
	Errors    fieldErrors
	First     bool // no account exists yet
	Closed    bool // signups are closed
	PlainHTTP bool // see plainHTTP
}

type settingsData struct {
	Errors          fieldErrors
	PasswordChanged bool
}

// requireUser sends visitors who aren't signed in to the login page. A
// GET remembers where they were going in ?next=. A form that was sent after
// the session ended goes back to its own page after login, and ?expired=1
// makes the login page explain. An HTMX request gets a 401 instead: the page
// stays as it is, with everything typed on it, and feedback.js says to log
// in from another tab.
func (s *Web) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.UserFrom(r.Context()); ok {
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("HX-Request") == "true" {
			s.renderError(w, r, http.StatusUnauthorized, "You've been signed out.")
			return
		}
		target := "/login?next=" + url.QueryEscape(r.URL.RequestURI())
		if r.Method == http.MethodPost {
			target = "/login?next=" + url.QueryEscape(formPage(r.URL.Path)) + "&expired=1"
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	})
}

// requireOwner answers 403 unless the signed-in user is the server's
// owner. It goes inside requireUser.
func (s *Web) requireOwner(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, _ := auth.UserFrom(r.Context()); !u.IsOwner {
			s.renderError(w, r, http.StatusForbidden, "Only this server's owner can open this page.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// formPage returns the page whose form posts to path. It goes by the path
// alone rather than the Referer header: after a form was rejected, the
// browser's address is the posted path, which has no page to go back to.
func formPage(path string) string {
	first, rest, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if first != "books" {
		return "/" + first // /shelves/3/delete is on /shelves
	}
	if rest == "" {
		return "/books/new"
	}
	id, _, _ := strings.Cut(rest, "/")
	return "/books/" + id // /books/7/copies/2 is on /books/7
}

// safeNext returns next if it is a path on this site, else "/". It
// rejects anything a browser could resolve to another host, such as
// "//evil.example" or "/\evil.example".
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.Contains(next, `\`) {
		return "/"
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return next
}

// parseForm reads a POSTed form of at most maxFormBody bytes.
func parseForm(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBody)
	return r.ParseForm()
}

// isSignedIn reports whether the request has a signed-in user.
func isSignedIn(r *http.Request) bool {
	_, ok := auth.UserFrom(r.Context())
	return ok
}

// loginPage serves GET /login. Before the first account exists it sends
// the visitor to sign up instead.
func (s *Web) loginPage(w http.ResponseWriter, r *http.Request) {
	if isSignedIn(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	has, err := s.auth.HasUsers(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !has {
		http.Redirect(w, r, "/signup", http.StatusSeeOther)
		return
	}
	s.renderLogin(w, r, http.StatusOK, loginData{
		Next: r.URL.Query().Get("next"), Expired: r.URL.Query().Get("expired") == "1",
	})
}

func (s *Web) renderLogin(w http.ResponseWriter, r *http.Request, status int, data loginData) {
	allowed, err := s.auth.SignupAllowed(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	data.SignupAllowed = allowed
	data.PlainHTTP = plainHTTP(r)
	data.Next = safeNext(data.Next)
	s.render(w, r, status, "login", data)
}

// login serves POST /login.
func (s *Web) login(w http.ResponseWriter, r *http.Request) {
	if err := parseForm(w, r); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "The form could not be read.")
		return
	}
	data := loginData{Login: strings.TrimSpace(r.PostForm.Get("login")), Next: r.PostForm.Get("next")}
	u, err := s.auth.Login(r.Context(), data.Login, r.PostForm.Get("password"), auth.ClientAddr(r))
	var limited *auth.RateLimitError
	if errors.As(err, &limited) {
		w.Header().Set("Retry-After", limited.RetryAfterSeconds())
		data.Error = tooManyAttempts(limited)
		s.renderLogin(w, r, http.StatusTooManyRequests, data)
		return
	}
	if errors.Is(err, auth.ErrInvalidCredentials) {
		data.Error = "Wrong username, email or password."
		s.renderLogin(w, r, http.StatusUnprocessableEntity, data)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.startSession(w, r, u, safeNext(data.Next))
}

// startSession signs u in on this browser and redirects to target.
func (s *Web) startSession(w http.ResponseWriter, r *http.Request, u auth.User, target string) {
	token, expires, err := s.auth.CreateSession(r.Context(), u.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	auth.SetCookie(w, r, token, expires)
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// signupPage serves GET /signup.
func (s *Web) signupPage(w http.ResponseWriter, r *http.Request) {
	if isSignedIn(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.renderSignup(w, r, http.StatusOK, signupData{})
}

func (s *Web) renderSignup(w http.ResponseWriter, r *http.Request, status int, data signupData) {
	has, err := s.auth.HasUsers(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	allowed, err := s.auth.SignupAllowed(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	data.First = !has
	data.Closed = !allowed
	data.PlainHTTP = plainHTTP(r)
	if data.Closed && status == http.StatusOK {
		status = http.StatusForbidden
	}
	s.render(w, r, status, "signup", data)
}

// signup serves POST /signup. A new account is signed in straight away.
func (s *Web) signup(w http.ResponseWriter, r *http.Request) {
	if isSignedIn(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if err := parseForm(w, r); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "The form could not be read.")
		return
	}
	data := signupData{
		Username: strings.TrimSpace(r.PostForm.Get("username")),
		Email:    strings.TrimSpace(r.PostForm.Get("email")),
	}
	password := r.PostForm.Get("password")
	if password != r.PostForm.Get("confirm_password") {
		data.Errors = fieldErrors{"confirm_password": "Passwords don't match."}
		s.renderSignup(w, r, http.StatusUnprocessableEntity, data)
		return
	}
	u, err := s.auth.Signup(r.Context(), data.Username, data.Email, password)
	var verr *auth.ValidationError
	switch {
	case errors.Is(err, auth.ErrSignupClosed):
		s.renderSignup(w, r, http.StatusForbidden, data)
		return
	case errors.As(err, &verr):
		data.Errors = fieldErrors{verr.Field: fieldSentence(verr.Field, verr.Message)}
		s.renderSignup(w, r, http.StatusUnprocessableEntity, data)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	s.startSession(w, r, u, "/")
}

// logout serves POST /logout. It needs no session, so a stale cookie can
// always be cleared.
func (s *Web) logout(w http.ResponseWriter, r *http.Request) {
	if err := s.auth.Logout(r.Context()); err != nil {
		s.serverError(w, r, err)
		return
	}
	auth.ClearCookie(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// settingsPage serves GET /settings.
func (s *Web) settingsPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "settings", settingsData{
		PasswordChanged: r.URL.Query().Get("saved") == "password",
	})
}

// changePassword serves POST /settings/password. Other sessions of the
// user end; this browser stays signed in.
func (s *Web) changePassword(w http.ResponseWriter, r *http.Request) {
	if err := parseForm(w, r); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "The form could not be read.")
		return
	}
	next := r.PostForm.Get("new_password")
	if next != r.PostForm.Get("confirm_password") {
		s.render(w, r, http.StatusUnprocessableEntity, "settings", settingsData{
			Errors: fieldErrors{"confirm_password": "Passwords don't match."},
		})
		return
	}
	err := s.auth.ChangePassword(r.Context(), r.PostForm.Get("current_password"), next)
	var limited *auth.RateLimitError
	if errors.As(err, &limited) {
		w.Header().Set("Retry-After", limited.RetryAfterSeconds())
		s.render(w, r, http.StatusTooManyRequests, "settings", settingsData{
			Errors: fieldErrors{"current_password": tooManyAttempts(limited)},
		})
		return
	}
	var verr *auth.ValidationError
	if errors.As(err, &verr) {
		s.render(w, r, http.StatusUnprocessableEntity, "settings", settingsData{
			Errors: fieldErrors{verr.Field: fieldSentence(verr.Field, verr.Message)},
		})
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/settings?saved=password", http.StatusSeeOther)
}

// plainHTTP reports whether r came over plain HTTP from another machine,
// so a password typed on the page crosses the network unencrypted. The
// login and signup pages warn about it. Both the address and the scheme
// are the client's as realip.From resolves them, so behind a trusted
// proxy they describe the client's hop to the proxy. A loopback client
// is this machine, or an untrusted proxy on it whose own transport we
// can't see.
func plainHTTP(r *http.Request) bool {
	c := realip.From(r)
	return !c.HTTPS && c.Addr.IsValid() && !c.Addr.IsLoopback()
}

// tooManyAttempts is the message for a refused login or password check.
func tooManyAttempts(e *auth.RateLimitError) string {
	if e.RetryAfter < time.Minute {
		if secs := max(1, int((e.RetryAfter+time.Second-1)/time.Second)); secs > 1 {
			return fmt.Sprintf("Too many attempts. Try again in %d seconds.", secs)
		}
		return "Too many attempts. Try again in a second."
	}
	minutes := int((e.RetryAfter + time.Minute - 1) / time.Minute)
	if minutes == 1 {
		return "Too many attempts. Try again in a minute."
	}
	return fmt.Sprintf("Too many attempts. Try again in %d minutes.", minutes)
}
