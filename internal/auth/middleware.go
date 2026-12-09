package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// CookieName is the name of the browser's session cookie.
const CookieName = "bibliobud_session"

type contextKey struct{}

// identity is what Middleware stores in the request context.
type identity struct {
	user      User
	tokenHash string
}

func identityFrom(ctx context.Context) (identity, bool) {
	id, ok := ctx.Value(contextKey{}).(identity)
	return id, ok
}

// UserFrom returns the signed-in user of a request that went through
// Middleware.
func UserFrom(ctx context.Context) (User, bool) {
	id, ok := identityFrom(ctx)
	return id.user, ok
}

// Middleware identifies the user making the request and puts them in the
// request context (see UserFrom). It never rejects a request: handlers
// that need a user check for one and answer in their own format.
//
// An "Authorization: Bearer <token>" header is used if present, and then
// it is the only credential considered. Otherwise the session cookie is.
// A browser session close to expiry is renewed, and its cookie re-sent.
//
// If the session lookup fails (a database error, not a bad token),
// onError answers the request instead of next, so each front end can
// reply in its own format.
func (s *Service) Middleware(next http.Handler, onError func(http.ResponseWriter, *http.Request, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, fromCookie := requestToken(r)
		if token == "" {
			next.ServeHTTP(w, r)
			return
		}
		u, sess, err := s.authenticate(r.Context(), token)
		switch {
		case errors.Is(err, errNoSession):
			// Not signed in. A stale cookie is left alone: the login
			// page replaces it.
		case err != nil:
			onError(w, r, err)
			return
		default:
			if sess.renewed && fromCookie {
				SetCookie(w, r, token, sess.expires)
			}
			ctx := context.WithValue(r.Context(), contextKey{}, identity{user: u, tokenHash: sess.tokenHash})
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

// requestToken returns the session token r carries, and whether it came
// from the cookie.
func requestToken(r *http.Request) (token string, fromCookie bool) {
	if h := r.Header.Get("Authorization"); h != "" {
		scheme, tok, ok := strings.Cut(h, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") {
			return "", false
		}
		return strings.TrimSpace(tok), false
	}
	if c, err := r.Cookie(CookieName); err == nil {
		return c.Value, true
	}
	return "", false
}

// SetCookie sends the session cookie for token, expiring at expires.
func SetCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
		HttpOnly: true,
		Secure:   IsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

// ClearCookie tells the browser to delete the session cookie.
func ClearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   IsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

// IsHTTPS reports whether the client reached us over HTTPS: directly, or
// through a proxy that set "X-Forwarded-Proto: https" (the first value, if
// proxies appended several).
//
// The header is trusted without a proxy allow-list because it is only
// used for the cookie's Secure flag. Only the client or its proxy can set
// it, and a forged "https" just makes that client's own cookie Secure.
// Don't use this for anything that affects other users.
func IsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}
