package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/library"
)

// shelfJSON is one of the user's shelves.
type shelfJSON struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Position  int    `json:"position"`
	BookCount int    `json:"book_count"`
}

func newShelfJSON(s library.Shelf) shelfJSON {
	return shelfJSON{ID: s.ID, Name: s.Name, Position: s.Position, BookCount: s.BookCount}
}

// listShelves handles GET /shelves: every shelf, by position and then
// name, in one page.
//
//	200 OK
//	{"items": [{"id": 3, "name": "Favourites", "position": 0, "book_count": 12}],
//	 "next_cursor": null}
func (a *API) listShelves(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	shelves, err := a.lib.Shelves(r.Context(), u.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	out := make([]shelfJSON, 0, len(shelves))
	for _, s := range shelves {
		out = append(out, newShelfJSON(s))
	}
	a.writeJSON(w, http.StatusOK, newList(out, ""))
}

// shelfRequest is the body of POST /shelves.
type shelfRequest struct {
	Name     string `json:"name"`
	Position int    `json:"position"`
}

// createShelf handles POST /shelves. position is optional (default 0).
//
//	POST /api/v1/shelves
//	{"name": "Favourites"}
//
//	201 Created
//	{"id": 3, "name": "Favourites", "position": 0, "book_count": 0}
//
// A name you already have, ignoring case, is 409 shelf_exists.
func (a *API) createShelf(w http.ResponseWriter, r *http.Request) {
	var req shelfRequest
	if !a.decodeJSON(w, r, &req) {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	s, err := a.lib.CreateShelf(r.Context(), u.ID, library.ShelfInput{Name: req.Name, Position: req.Position})
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusCreated, newShelfJSON(s))
}

// updateShelf handles PATCH /shelves/{id}: change the fields present,
// name and position.
//
//	PATCH /api/v1/shelves/3
//	{"name": "All-time favourites", "position": 1}
//
//	200 OK, with the shelf
func (a *API) updateShelf(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathID(w, r, "id")
	if !ok {
		return
	}
	var fields map[string]json.RawMessage
	if !a.decodeJSON(w, r, &fields) {
		return
	}
	var p library.ShelfPatch
	for name, raw := range fields {
		var err error
		switch name {
		case "name":
			p.Name = new(string)
			err = decodeField(raw, p.Name)
		case "position":
			p.Position = new(int)
			err = decodeField(raw, p.Position)
		default:
			a.writeError(w, http.StatusBadRequest, "invalid_json", "unknown field "+strconv.Quote(name))
			return
		}
		if err != nil {
			a.writeError(w, http.StatusBadRequest, "invalid_json", name+" has the wrong type")
			return
		}
	}
	u, _ := auth.UserFrom(r.Context())
	s, err := a.lib.UpdateShelf(r.Context(), u.ID, id, p)
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusOK, newShelfJSON(s))
}

// deleteShelf handles DELETE /shelves/{id}. Its books stay in the
// library. 204 No Content.
func (a *API) deleteShelf(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathID(w, r, "id")
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := a.lib.DeleteShelf(r.Context(), u.ID, id); err != nil {
		a.libraryError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// addShelfBook handles PUT /shelves/{id}/books/{book_id}: put a book on a
// shelf, adding it to the library first if it isn't there. Doing it
// twice changes nothing. 204 No Content.
func (a *API) addShelfBook(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathID(w, r, "id")
	if !ok {
		return
	}
	bookID, ok := a.pathID(w, r, "book_id")
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := a.lib.AddToShelf(r.Context(), u.ID, id, bookID); err != nil {
		a.libraryError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// removeShelfBook handles DELETE /shelves/{id}/books/{book_id}: take a
// book off a shelf. The book stays in the library. A book that isn't on
// the shelf is not an error. 204 No Content.
func (a *API) removeShelfBook(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathID(w, r, "id")
	if !ok {
		return
	}
	bookID, ok := a.pathID(w, r, "book_id")
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := a.lib.RemoveFromShelf(r.Context(), u.ID, id, bookID); err != nil {
		a.libraryError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
