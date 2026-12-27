package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
)

// workJSON is a work: a book in the general sense, with its editions.
type workJSON struct {
	WorkID   int64      `json:"work_id"`
	Editions []bookJSON `json:"editions"`
}

func newWorkJSON(w books.Work) workJSON {
	return workJSON{WorkID: w.ID, Editions: newBooksJSON(w.Editions)}
}

func newBooksJSON(bs []books.Book) []bookJSON {
	out := make([]bookJSON, 0, len(bs))
	for _, b := range bs {
		out = append(out, newBookJSON(b))
	}
	return out
}

// listMatches handles GET /books/matches/{book_id}: stored works that look
// like the same book, at most 5, for a person to choose from. There is one
// page: next_cursor is always null.
//
//	GET /api/v1/books/matches/42
//
//	200 OK
//	{"items": [{"work_id": 12, "editions": [{"id": 12, …}]}], "next_cursor": null}
//
// Errors: 404 book_not_found.
func (a *API) listMatches(w http.ResponseWriter, r *http.Request) {
	bookID, ok := a.pathID(w, r, "book_id")
	if !ok {
		return
	}
	found, err := a.books.Matches(r.Context(), bookID)
	if errors.Is(err, books.ErrNotFound) {
		err = library.ErrBookNotFound
	}
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	items := make([]workJSON, 0, len(found))
	for _, m := range found {
		items = append(items, newWorkJSON(m))
	}
	a.writeJSON(w, http.StatusOK, newList(items, ""))
}

// setWork handles PUT /books/{book_id}/work: make the book an edition of
// another work, or, with null, of a new work of its own. Everyone's copies
// and entries follow (see "Editions and works" in docs/design.md).
//
//	PUT /api/v1/books/42/work
//	{"work_id": 12}
//
//	200 OK, with the work the book is now in
//	{"work_id": 12, "editions": [{"id": 12, …}, {"id": 42, …}]}
//
// The server's owner can move any edition; anyone else only one that is
// alone in its work and in nobody else's library.
//
// Errors: 403 owner_only, 404 book_not_found or work_not_found, 422
// invalid_field.
func (a *API) setWork(w http.ResponseWriter, r *http.Request) {
	bookID, ok := a.pathID(w, r, "book_id")
	if !ok {
		return
	}
	var req struct {
		WorkID json.RawMessage `json:"work_id"` // null is a value; leaving it out is a mistake
	}
	if !a.decodeJSON(w, r, &req) {
		return
	}
	var workID int64
	if !bytes.Equal(req.WorkID, []byte("null")) {
		if json.Unmarshal(req.WorkID, &workID) != nil || workID < 1 {
			a.writeError(w, http.StatusUnprocessableEntity, "invalid_field", "work_id must be a work's id, or null for a new work")
			return
		}
	}
	u, _ := auth.UserFrom(r.Context())
	if err := a.lib.MoveEdition(r.Context(), u.ID, u.IsOwner, bookID, workID); err != nil {
		a.libraryError(w, r, err)
		return
	}
	b, err := a.books.ByID(r.Context(), bookID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.writeWork(w, r, b.WorkID)
}

// joinWork handles POST /works/{work_id}/join: move every edition of this
// work to another one, and delete it. Owner only. Everyone's copies and
// entries follow, and two entries of one person become one.
//
//	POST /api/v1/works/31/join
//	{"into": 12}
//
//	200 OK, with work 12, as in setWork
//
// Errors: 403 owner_only, 404 work_not_found (either of the two), 422
// invalid_field (into is missing, or the same work).
func (a *API) joinWork(w http.ResponseWriter, r *http.Request) {
	workID, ok := a.pathID(w, r, "work_id")
	if !ok {
		return
	}
	var req struct {
		Into int64 `json:"into"`
	}
	if !a.decodeJSON(w, r, &req) {
		return
	}
	if req.Into < 1 {
		a.writeError(w, http.StatusUnprocessableEntity, "invalid_field", "into must be a work's id")
		return
	}
	if err := a.lib.JoinWorks(r.Context(), workID, req.Into); err != nil {
		a.libraryError(w, r, err)
		return
	}
	a.writeWork(w, r, req.Into)
}

// writeWork answers 200 with a work and its editions.
func (a *API) writeWork(w http.ResponseWriter, r *http.Request, workID int64) {
	work, err := a.books.Editions(r.Context(), workID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusOK, newWorkJSON(work))
}

// showEdition handles PUT /library/{book_id}/edition: your entry shows this
// edition from now on. There is no body.
//
//	PUT /api/v1/library/42/edition
//
//	200 OK, with the entry
//
// Errors: 404 not_in_library.
func (a *API) showEdition(w http.ResponseWriter, r *http.Request) {
	bookID, ok := a.pathID(w, r, "book_id")
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	e, err := a.lib.ShowEdition(r.Context(), u.ID, bookID)
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusOK, newEntryJSON(e))
}
