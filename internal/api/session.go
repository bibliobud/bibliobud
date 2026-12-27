package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth"
)

// userJSON is a user as the API shows it. Email is null when the user
// has none.
type userJSON struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	Email     *string   `json:"email"`
	IsOwner   bool      `json:"is_owner"` // the server's owner; see POST /users
	CreatedAt time.Time `json:"created_at"`
}

func newUserJSON(u auth.User) userJSON {
	j := userJSON{ID: u.ID, Username: u.Username, IsOwner: u.IsOwner, CreatedAt: u.CreatedAt}
	if u.Email != "" {
		j.Email = &u.Email
	}
	return j
}

type createSessionRequest struct {
	Login    string `json:"login"` // username or email
	Password string `json:"password"`
}

type createSessionResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	User      userJSON  `json:"user"`
}

// createSession handles POST /session: log in and return a token.
//
//	POST /api/v1/session
//	{"login": "ada", "password": "…"}
//
//	201 Created
//	{"token": "<64 hex chars>", "expires_at": "…", "user": {…}}
//
// The token goes in "Authorization: Bearer <token>". No cookie is set.
// Errors: 400 invalid_json, 413 request_too_large, 422 invalid_field
// (login or password missing), 401 invalid_credentials, 429
// too_many_attempts (with Retry-After, in seconds; the password was not
// checked).
func (a *API) createSession(w http.ResponseWriter, r *http.Request) {
	var req createSessionRequest
	if !a.decodeJSON(w, r, &req) {
		return
	}
	if req.Login == "" {
		a.writeError(w, http.StatusUnprocessableEntity, "invalid_field", "login is required")
		return
	}
	if req.Password == "" {
		a.writeError(w, http.StatusUnprocessableEntity, "invalid_field", "password is required")
		return
	}
	u, err := a.auth.Login(r.Context(), req.Login, req.Password, auth.ClientAddr(r))
	var limited *auth.RateLimitError
	if errors.As(err, &limited) {
		w.Header().Set("Retry-After", limited.RetryAfterSeconds())
		a.writeError(w, http.StatusTooManyRequests, "too_many_attempts", "too many login attempts; try again later")
		return
	}
	if errors.Is(err, auth.ErrInvalidCredentials) {
		a.writeError(w, http.StatusUnauthorized, "invalid_credentials", err.Error())
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	token, expires, err := a.auth.CreateSession(r.Context(), u.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusCreated, createSessionResponse{Token: token, ExpiresAt: expires, User: newUserJSON(u)})
}

// deleteSession handles DELETE /session: log out, ending the session the
// request was made with.
func (a *API) deleteSession(w http.ResponseWriter, r *http.Request) {
	if err := a.auth.Logout(r.Context()); err != nil {
		a.serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// me handles GET /me: the signed-in user.
func (a *API) me(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context()) // requireUser guarantees one
	a.writeJSON(w, http.StatusOK, newUserJSON(u))
}
