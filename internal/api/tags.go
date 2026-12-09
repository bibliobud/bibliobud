package api

import "net/http"

// listTags handles GET /tags.
func (a *API) listTags(w http.ResponseWriter, r *http.Request) {
	a.notImplemented(w)
}

// createTag handles POST /tags.
func (a *API) createTag(w http.ResponseWriter, r *http.Request) {
	a.notImplemented(w)
}

// updateTag handles PATCH /tags/{id}.
func (a *API) updateTag(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "id"); !ok {
		return
	}
	a.notImplemented(w)
}

// deleteTag handles DELETE /tags/{id}.
func (a *API) deleteTag(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "id"); !ok {
		return
	}
	a.notImplemented(w)
}

// addBookTag handles PUT /library/{book_id}/tags/{tag_id}.
func (a *API) addBookTag(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "book_id"); !ok {
		return
	}
	if _, ok := a.pathID(w, r, "tag_id"); !ok {
		return
	}
	a.notImplemented(w)
}

// removeBookTag handles DELETE /library/{book_id}/tags/{tag_id}.
func (a *API) removeBookTag(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.pathID(w, r, "book_id"); !ok {
		return
	}
	if _, ok := a.pathID(w, r, "tag_id"); !ok {
		return
	}
	a.notImplemented(w)
}
