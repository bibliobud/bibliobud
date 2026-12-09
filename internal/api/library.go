package api

import "net/http"

// listLibrary handles GET /library?status=&shelf=&tag=&cursor=&limit=.
func (a *API) listLibrary(w http.ResponseWriter, r *http.Request) {
	a.notImplemented(w)
}

// getEntry handles GET /library/{book_id}: the entry with copies, shelves
// and tags.
func (a *API) getEntry(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "book_id"); !ok {
		return
	}
	a.notImplemented(w)
}

// putEntry handles PUT /library/{book_id}: set status, rating, dates and
// notes.
func (a *API) putEntry(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "book_id"); !ok {
		return
	}
	a.notImplemented(w)
}

// deleteEntry handles DELETE /library/{book_id}.
func (a *API) deleteEntry(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "book_id"); !ok {
		return
	}
	a.notImplemented(w)
}

// addCopy handles POST /library/{book_id}/copies.
func (a *API) addCopy(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "book_id"); !ok {
		return
	}
	a.notImplemented(w)
}

// updateCopy handles PATCH /copies/{id}.
func (a *API) updateCopy(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "id"); !ok {
		return
	}
	a.notImplemented(w)
}

// deleteCopy handles DELETE /copies/{id}.
func (a *API) deleteCopy(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "id"); !ok {
		return
	}
	a.notImplemented(w)
}
