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

// methodNotAllowed answers a known path requested with a method it does
// not support.
func (s *Web) methodNotAllowed(allow string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", allow)
		s.renderError(w, r, http.StatusMethodNotAllowed, "This page can't be used that way.")
	})
}
