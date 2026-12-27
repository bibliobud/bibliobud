package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/bibliobud/bibliobud/internal/auth"
)

type usersData struct {
	Username string
	Email    string
	Errors   fieldErrors
	Added    bool // a user was just added
}

// usersPage serves GET /users: the form the server's owner adds users
// with.
func (s *Web) usersPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "users", usersData{Added: r.URL.Query().Get("notice") == "added"})
}

// createUser serves POST /users. The owner stays signed in as themselves.
func (s *Web) createUser(w http.ResponseWriter, r *http.Request) {
	if err := parseForm(w, r); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "The form could not be read.")
		return
	}
	data := usersData{
		Username: strings.TrimSpace(r.PostForm.Get("username")),
		Email:    strings.TrimSpace(r.PostForm.Get("email")),
	}
	password := r.PostForm.Get("password")
	if password != r.PostForm.Get("confirm_password") {
		data.Errors = fieldErrors{"confirm_password": "Passwords don't match."}
		s.render(w, r, http.StatusUnprocessableEntity, "users", data)
		return
	}
	_, err := s.auth.CreateUser(r.Context(), data.Username, data.Email, password)
	var verr *auth.ValidationError
	if errors.As(err, &verr) {
		data.Errors = fieldErrors{verr.Field: fieldSentence(verr.Field, verr.Message)}
		s.render(w, r, http.StatusUnprocessableEntity, "users", data)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/users?notice=added", http.StatusSeeOther)
}
