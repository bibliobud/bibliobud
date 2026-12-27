package api

import (
	"errors"
	"net/http"

	"github.com/bibliobud/bibliobud/internal/auth"
)

type createUserRequest struct {
	Username string `json:"username"`
	Email    string `json:"email"` // optional
	Password string `json:"password"`
}

// createUser handles POST /users: the server's owner adds a user, whether
// signups are open or closed. The new user is not an owner.
//
//	POST /api/v1/users
//	{"username": "bob", "email": "bob@example.com", "password": "…"}
//
//	201 Created
//	{"id": 2, "username": "bob", "email": "bob@example.com", "is_owner": false, "created_at": "…"}
//
// Errors: 403 owner_only (anyone else; see requireOwner), 400
// invalid_json, 413 request_too_large, 422 invalid_field (a value breaks
// a rule), 409 user_exists (the username or email is taken, ignoring
// case).
func (a *API) createUser(w http.ResponseWriter, r *http.Request) {
	var req createUserRequest
	if !a.decodeJSON(w, r, &req) {
		return
	}
	u, err := a.auth.CreateUser(r.Context(), req.Username, req.Email, req.Password)
	var verr *auth.ValidationError
	switch {
	case errors.As(err, &verr) && verr.Taken:
		a.writeError(w, http.StatusConflict, "user_exists", verr.Error())
	case errors.As(err, &verr):
		a.writeError(w, http.StatusUnprocessableEntity, "invalid_field", verr.Error())
	case err != nil:
		a.serverError(w, r, err)
	default:
		a.writeJSON(w, http.StatusCreated, newUserJSON(u))
	}
}
