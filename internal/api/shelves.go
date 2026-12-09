package api

import "net/http"

// listShelves handles GET /shelves.
func (a *API) listShelves(w http.ResponseWriter, r *http.Request) {
	a.notImplemented(w)
}

// createShelf handles POST /shelves.
func (a *API) createShelf(w http.ResponseWriter, r *http.Request) {
	a.notImplemented(w)
}

// updateShelf handles PATCH /shelves/{id}.
func (a *API) updateShelf(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "id"); !ok {
		return
	}
	a.notImplemented(w)
}

// deleteShelf handles DELETE /shelves/{id}.
func (a *API) deleteShelf(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "id"); !ok {
		return
	}
	a.notImplemented(w)
}

// addShelfBook handles PUT /shelves/{id}/books/{book_id}.
func (a *API) addShelfBook(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "id"); !ok {
		return
	}
	if _, ok := a.pathID(w, r, "book_id"); !ok {
		return
	}
	a.notImplemented(w)
}

// removeShelfBook handles DELETE /shelves/{id}/books/{book_id}.
func (a *API) removeShelfBook(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "id"); !ok {
		return
	}
	if _, ok := a.pathID(w, r, "book_id"); !ok {
		return
	}
	a.notImplemented(w)
}
