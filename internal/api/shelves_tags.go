package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/library"
)

// Shelves and tags work the same way in the API, so most handlers here
// serve both and take the kind from the route table. The ones that differ
// are written out for each: only a shelf can be created with a position,
// and the paths that link a book to a shelf or tag order their ids
// differently.

// collectionJSON is one of the user's shelves or tags. Position is nil,
// and left out, for a tag.
type collectionJSON struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Position  *int   `json:"position,omitempty"`
	BookCount int    `json:"book_count"`
}

func newCollectionJSON(c library.Collection) collectionJSON {
	out := collectionJSON{ID: c.ID, Name: c.Name, BookCount: c.BookCount}
	if c.Kind == library.Shelf {
		out.Position = &c.Position
	}
	return out
}

func newCollectionsJSON(cs []library.Collection) []collectionJSON {
	out := make([]collectionJSON, 0, len(cs))
	for _, c := range cs {
		out = append(out, newCollectionJSON(c))
	}
	return out
}

// listCollections handles GET /shelves (by position, then name) and
// GET /tags (by name): every one, in one page.
//
//	GET /api/v1/shelves
//	200 OK
//	{"items": [{"id": 3, "name": "Favourites", "position": 0, "book_count": 12}],
//	 "next_cursor": null}
//
//	GET /api/v1/tags
//	200 OK
//	{"items": [{"id": 5, "name": "re-read", "book_count": 3}], "next_cursor": null}
func (a *API) listCollections(kind library.CollectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		cs, err := a.lib.Collections(r.Context(), u.ID, kind)
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		a.writeJSON(w, http.StatusOK, newList(newCollectionsJSON(cs), ""))
	}
}

// shelfBody is the body of POST /shelves. Error messages for a value of
// the wrong type include the names of these types.
type shelfBody struct {
	Name     string `json:"name"`
	Position int    `json:"position"`
}

// nameBody is the body of POST /tags.
type nameBody struct {
	Name string `json:"name"`
}

// createShelf handles POST /shelves. The position is optional (default
// 0). A name you already have, ignoring case, is 409 shelf_exists.
//
//	POST /api/v1/shelves
//	{"name": "Favourites"}
//	201 Created
//	{"id": 3, "name": "Favourites", "position": 0, "book_count": 0}
func (a *API) createShelf(w http.ResponseWriter, r *http.Request) {
	var body shelfBody
	if !a.decodeJSON(w, r, &body) {
		return
	}
	a.createCollection(w, r, library.Shelf, body.Name, body.Position)
}

// createTag handles POST /tags. A name you already have, ignoring case,
// is 409 tag_exists.
//
//	POST /api/v1/tags
//	{"name": "re-read"}
//	201 Created
//	{"id": 5, "name": "re-read", "book_count": 0}
func (a *API) createTag(w http.ResponseWriter, r *http.Request) {
	var body nameBody
	if !a.decodeJSON(w, r, &body) {
		return
	}
	a.createCollection(w, r, library.Tag, body.Name, 0)
}

// createCollection does the shared part of createShelf and createTag.
func (a *API) createCollection(w http.ResponseWriter, r *http.Request, kind library.CollectionKind, name string, position int) {
	u, _ := auth.UserFrom(r.Context())
	c, err := a.lib.CreateCollection(r.Context(), u.ID, kind, name, position)
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusCreated, newCollectionJSON(c))
}

// updateCollection handles PATCH /shelves/{id}, which changes the fields
// present (name and position), and PATCH /tags/{id}, which renames the
// tag (name is required). A null field is a type error, not "".
//
//	PATCH /api/v1/shelves/3
//	{"name": "All-time favourites", "position": 1}
//	200 OK, with the shelf
//
//	PATCH /api/v1/tags/5
//	{"name": "reread"}
//	200 OK, with the tag
func (a *API) updateCollection(kind library.CollectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := a.pathID(w, r, "id")
		if !ok {
			return
		}
		var fields map[string]json.RawMessage
		if !a.decodeJSON(w, r, &fields) {
			return
		}
		var p library.CollectionPatch
		if kind == library.Tag {
			// A name is all a tag has, so it is required: left out, it
			// is blank, which UpdateCollection rejects.
			p.Name = new(string)
		}
		for field, raw := range fields {
			var err error
			switch {
			case field == "name":
				p.Name = new(string)
				err = decodeField(raw, p.Name)
			case field == "position" && kind == library.Shelf:
				p.Position = new(int)
				err = decodeField(raw, p.Position)
			default:
				a.writeError(w, http.StatusBadRequest, "invalid_json", "unknown field "+strconv.Quote(field))
				return
			}
			if err != nil {
				a.writeError(w, http.StatusBadRequest, "invalid_json", field+" has the wrong type")
				return
			}
		}
		u, _ := auth.UserFrom(r.Context())
		c, err := a.lib.UpdateCollection(r.Context(), u.ID, library.CollectionID{Kind: kind, ID: id}, p)
		if err != nil {
			a.libraryError(w, r, err)
			return
		}
		a.writeJSON(w, http.StatusOK, newCollectionJSON(c))
	}
}

// deleteCollection handles DELETE /shelves/{id} and DELETE /tags/{id}.
// The books stay in the library; a deleted tag comes off every book. 204
// No Content.
func (a *API) deleteCollection(kind library.CollectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := a.pathID(w, r, "id")
		if !ok {
			return
		}
		u, _ := auth.UserFrom(r.Context())
		if err := a.lib.DeleteCollection(r.Context(), u.ID, library.CollectionID{Kind: kind, ID: id}); err != nil {
			a.libraryError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// addToShelf handles PUT /shelves/{id}/books/{book_id}: put a book on a
// shelf, adding it to the library first if it isn't there. Doing it twice
// changes nothing. 204 No Content.
func (a *API) addToShelf(w http.ResponseWriter, r *http.Request) {
	if id, bookID, ok := a.pathIDs(w, r, "id", "book_id"); ok {
		a.addToCollection(w, r, library.CollectionID{Kind: library.Shelf, ID: id}, bookID)
	}
}

// tagBook handles PUT /library/{book_id}/tags/{tag_id}: tag a book,
// adding it to the library first if it isn't there. Doing it twice
// changes nothing. 204 No Content.
func (a *API) tagBook(w http.ResponseWriter, r *http.Request) {
	if bookID, id, ok := a.pathIDs(w, r, "book_id", "tag_id"); ok {
		a.addToCollection(w, r, library.CollectionID{Kind: library.Tag, ID: id}, bookID)
	}
}

// removeFromShelf handles DELETE /shelves/{id}/books/{book_id}. The book
// stays in the library. A book that isn't on the shelf is not an error.
// 204 No Content.
func (a *API) removeFromShelf(w http.ResponseWriter, r *http.Request) {
	if id, bookID, ok := a.pathIDs(w, r, "id", "book_id"); ok {
		a.removeFromCollection(w, r, library.CollectionID{Kind: library.Shelf, ID: id}, bookID)
	}
}

// untagBook handles DELETE /library/{book_id}/tags/{tag_id}. The book
// stays in the library. A book without the tag is not an error. 204 No
// Content.
func (a *API) untagBook(w http.ResponseWriter, r *http.Request) {
	if bookID, id, ok := a.pathIDs(w, r, "book_id", "tag_id"); ok {
		a.removeFromCollection(w, r, library.CollectionID{Kind: library.Tag, ID: id}, bookID)
	}
}

// pathIDs parses two path values. Name them in path order, so that the
// first bad one is the one reported.
func (a *API) pathIDs(w http.ResponseWriter, r *http.Request, first, second string) (id1, id2 int64, ok bool) {
	if id1, ok = a.pathID(w, r, first); !ok {
		return 0, 0, false
	}
	id2, ok = a.pathID(w, r, second)
	return id1, id2, ok
}

func (a *API) addToCollection(w http.ResponseWriter, r *http.Request, c library.CollectionID, bookID int64) {
	u, _ := auth.UserFrom(r.Context())
	if err := a.lib.AddToCollection(r.Context(), u.ID, c, bookID); err != nil {
		a.libraryError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) removeFromCollection(w http.ResponseWriter, r *http.Request, c library.CollectionID, bookID int64) {
	u, _ := auth.UserFrom(r.Context())
	if err := a.lib.RemoveFromCollection(r.Context(), u.ID, c, bookID); err != nil {
		a.libraryError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
