package api

import (
	"net/http"
	"strings"
)

// lookupISBN handles GET /books/isbn/{isbn}: local cache, then Open Library.
func (a *API) lookupISBN(w http.ResponseWriter, r *http.Request) {
	_ = r.PathValue("isbn") // normalized and validated by the books package
	a.notImplemented(w)
}

// searchBooks handles GET /books/search?q=.
func (a *API) searchBooks(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(r.URL.Query().Get("q")) == "" {
		a.writeError(w, http.StatusBadRequest, "missing_query", "q is required")
		return
	}
	a.notImplemented(w)
}

// createBook handles POST /books: manual entry.
func (a *API) createBook(w http.ResponseWriter, r *http.Request) {
	a.notImplemented(w)
}
