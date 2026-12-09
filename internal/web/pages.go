package web

import "net/http"

// home serves GET /. It is a placeholder until the library page exists.
func (s *Web) home(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "home", nil)
}

// notFound serves every path no other route matches.
func (s *Web) notFound(w http.ResponseWriter, r *http.Request) {
	s.renderError(w, r, http.StatusNotFound, "There's no page at this address.")
}
