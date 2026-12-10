package api

import (
	"encoding/json"
	"net/http"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/library"
)

// tagJSON is one of the user's tags.
type tagJSON struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	BookCount int    `json:"book_count"`
}

func newTagJSON(t library.Tag) tagJSON {
	return tagJSON{ID: t.ID, Name: t.Name, BookCount: t.BookCount}
}

// tagRequest is the body of POST /tags and PATCH /tags/{id}.
type tagRequest struct {
	Name string `json:"name"`
}

// listTags handles GET /tags: every tag, by name, in one page.
//
//	200 OK
//	{"items": [{"id": 5, "name": "re-read", "book_count": 3}], "next_cursor": null}
func (a *API) listTags(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	tags, err := a.lib.Tags(r.Context(), u.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	out := make([]tagJSON, 0, len(tags))
	for _, t := range tags {
		out = append(out, newTagJSON(t))
	}
	a.writeJSON(w, http.StatusOK, newList(out, ""))
}

// createTag handles POST /tags.
//
//	POST /api/v1/tags
//	{"name": "re-read"}
//
//	201 Created
//	{"id": 5, "name": "re-read", "book_count": 0}
//
// A name you already have, ignoring case, is 409 tag_exists.
func (a *API) createTag(w http.ResponseWriter, r *http.Request) {
	var req tagRequest
	if !a.decodeJSON(w, r, &req) {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	t, err := a.lib.CreateTag(r.Context(), u.ID, req.Name)
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusCreated, newTagJSON(t))
}

// updateTag handles PATCH /tags/{id}: rename a tag. name is required.
//
//	PATCH /api/v1/tags/5
//	{"name": "reread"}
//
//	200 OK, with the tag
func (a *API) updateTag(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathID(w, r, "id")
	if !ok {
		return
	}
	// Like PATCH /shelves/{id}: a null name is a type error, not "".
	var req struct {
		Name json.RawMessage `json:"name"`
	}
	if !a.decodeJSON(w, r, &req) {
		return
	}
	var name string
	if req.Name != nil {
		if err := decodeField(req.Name, &name); err != nil {
			a.writeError(w, http.StatusBadRequest, "invalid_json", "name has the wrong type")
			return
		}
	}
	u, _ := auth.UserFrom(r.Context())
	t, err := a.lib.RenameTag(r.Context(), u.ID, id, name)
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusOK, newTagJSON(t))
}

// deleteTag handles DELETE /tags/{id}: delete a tag and remove it from
// every book. 204 No Content.
func (a *API) deleteTag(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathID(w, r, "id")
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := a.lib.DeleteTag(r.Context(), u.ID, id); err != nil {
		a.libraryError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// addBookTag handles PUT /library/{book_id}/tags/{tag_id}: tag a book,
// adding it to the library first if it isn't there. Doing it twice
// changes nothing. 204 No Content.
func (a *API) addBookTag(w http.ResponseWriter, r *http.Request) {
	bookID, ok := a.pathID(w, r, "book_id")
	if !ok {
		return
	}
	tagID, ok := a.pathID(w, r, "tag_id")
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := a.lib.TagBook(r.Context(), u.ID, bookID, tagID); err != nil {
		a.libraryError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// removeBookTag handles DELETE /library/{book_id}/tags/{tag_id}: remove a
// tag from a book. A book without the tag is not an error. 204 No
// Content.
func (a *API) removeBookTag(w http.ResponseWriter, r *http.Request) {
	bookID, ok := a.pathID(w, r, "book_id")
	if !ok {
		return
	}
	tagID, ok := a.pathID(w, r, "tag_id")
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := a.lib.UntagBook(r.Context(), u.ID, bookID, tagID); err != nil {
		a.libraryError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
