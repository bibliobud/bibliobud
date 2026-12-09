package api

import "net/http"

// createSession handles POST /session: log in and return a token.
func (a *API) createSession(w http.ResponseWriter, r *http.Request) {
	a.notImplemented(w)
}

// deleteSession handles DELETE /session: log out.
func (a *API) deleteSession(w http.ResponseWriter, r *http.Request) {
	a.notImplemented(w)
}

// me handles GET /me: the signed-in user.
func (a *API) me(w http.ResponseWriter, r *http.Request) {
	a.notImplemented(w)
}
