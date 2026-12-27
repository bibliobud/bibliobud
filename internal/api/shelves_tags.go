package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/library"
)

// Shelves and tags work the same way in the API: list, create, update and
// delete them, and link books to them. A collectionKind holds what
// differs, like web's collectionKind and library's kind. Only shelves have
// a position.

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

// tagJSON is one of the user's tags.
type tagJSON struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	BookCount int    `json:"book_count"`
}

func newTagJSON(t library.Tag) tagJSON {
	return tagJSON{ID: t.ID, Name: t.Name, BookCount: t.BookCount}
}

type collectionKind struct {
	idParam    string // the path value naming the shelf or tag in its book-link routes
	bookFirst  bool   // the book-link path names the book first: /library/{book_id}/tags/{tag_id}
	positioned bool   // shelves have a position; tags don't

	// list, create and update return shelfJSON or tagJSON values.
	list   func(ctx context.Context, userID int64) ([]any, error)
	create func(ctx context.Context, userID int64, name string, position int) (any, error)
	update func(ctx context.Context, userID, id int64, name *string, position *int) (any, error)
	remove func(ctx context.Context, userID, id int64) error
	add    func(ctx context.Context, userID, id, bookID int64) error
	unlink func(ctx context.Context, userID, id, bookID int64) error
}

func (a *API) shelfKind() *collectionKind {
	return &collectionKind{
		idParam: "id", positioned: true,
		list: func(ctx context.Context, uid int64) ([]any, error) {
			ss, err := a.lib.Shelves(ctx, uid)
			out := make([]any, 0, len(ss))
			for _, s := range ss {
				out = append(out, newShelfJSON(s))
			}
			return out, err
		},
		create: func(ctx context.Context, uid int64, name string, position int) (any, error) {
			s, err := a.lib.CreateShelf(ctx, uid, library.ShelfInput{Name: name, Position: position})
			return newShelfJSON(s), err
		},
		update: func(ctx context.Context, uid, id int64, name *string, position *int) (any, error) {
			s, err := a.lib.UpdateShelf(ctx, uid, id, library.ShelfPatch{Name: name, Position: position})
			return newShelfJSON(s), err
		},
		remove: a.lib.DeleteShelf,
		add:    a.lib.AddToShelf,
		unlink: a.lib.RemoveFromShelf,
	}
}

func (a *API) tagKind() *collectionKind {
	return &collectionKind{
		idParam: "tag_id", bookFirst: true,
		list: func(ctx context.Context, uid int64) ([]any, error) {
			ts, err := a.lib.Tags(ctx, uid)
			out := make([]any, 0, len(ts))
			for _, t := range ts {
				out = append(out, newTagJSON(t))
			}
			return out, err
		},
		create: func(ctx context.Context, uid int64, name string, _ int) (any, error) {
			t, err := a.lib.CreateTag(ctx, uid, name)
			return newTagJSON(t), err
		},
		update: func(ctx context.Context, uid, id int64, name *string, _ *int) (any, error) {
			// A rename is all a tag has, so name is required: an absent
			// name is blank, which RenameTag rejects.
			var n string
			if name != nil {
				n = *name
			}
			t, err := a.lib.RenameTag(ctx, uid, id, n)
			return newTagJSON(t), err
		},
		remove: a.lib.DeleteTag,
		add: func(ctx context.Context, uid, id, bookID int64) error {
			return a.lib.TagBook(ctx, uid, bookID, id)
		},
		unlink: func(ctx context.Context, uid, id, bookID int64) error {
			return a.lib.UntagBook(ctx, uid, bookID, id)
		},
	}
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
func (a *API) listCollections(k *collectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		items, err := k.list(r.Context(), u.ID)
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		a.writeJSON(w, http.StatusOK, newList(items, ""))
	}
}

// nameBody is the body of POST /tags, and part of POST /shelves.
type nameBody struct {
	Name string `json:"name"`
}

// shelfBody is the body of POST /shelves.
type shelfBody struct {
	nameBody
	Position int `json:"position"`
}

// createCollection handles POST /shelves and POST /tags. A shelf's
// position is optional (default 0); a tag has none.
//
//	POST /api/v1/shelves
//	{"name": "Favourites"}
//	201 Created
//	{"id": 3, "name": "Favourites", "position": 0, "book_count": 0}
//
//	POST /api/v1/tags
//	{"name": "re-read"}
//	201 Created
//	{"id": 5, "name": "re-read", "book_count": 0}
//
// A name you already have, ignoring case, is 409 shelf_exists or
// tag_exists.
func (a *API) createCollection(k *collectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body shelfBody
		var dst any = &body
		if !k.positioned {
			dst = &body.nameBody // so "position" is an unknown field
		}
		if !a.decodeJSON(w, r, dst) {
			return
		}
		u, _ := auth.UserFrom(r.Context())
		c, err := k.create(r.Context(), u.ID, body.Name, body.Position)
		if err != nil {
			a.libraryError(w, r, err)
			return
		}
		a.writeJSON(w, http.StatusCreated, c)
	}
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
func (a *API) updateCollection(k *collectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := a.pathID(w, r, "id")
		if !ok {
			return
		}
		var fields map[string]json.RawMessage
		if !a.decodeJSON(w, r, &fields) {
			return
		}
		var name *string
		var position *int
		for field, raw := range fields {
			var err error
			switch {
			case field == "name":
				name = new(string)
				err = decodeField(raw, name)
			case field == "position" && k.positioned:
				position = new(int)
				err = decodeField(raw, position)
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
		c, err := k.update(r.Context(), u.ID, id, name, position)
		if err != nil {
			a.libraryError(w, r, err)
			return
		}
		a.writeJSON(w, http.StatusOK, c)
	}
}

// deleteCollection handles DELETE /shelves/{id} and DELETE /tags/{id}.
// The books stay in the library; a deleted tag comes off every book. 204
// No Content.
func (a *API) deleteCollection(k *collectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := a.pathID(w, r, "id")
		if !ok {
			return
		}
		u, _ := auth.UserFrom(r.Context())
		if err := k.remove(r.Context(), u.ID, id); err != nil {
			a.libraryError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// linkIDs parses the shelf or tag id and the book id of a book-link
// route, in path order, so the first bad one is the one reported.
func (a *API) linkIDs(w http.ResponseWriter, r *http.Request, k *collectionKind) (id, bookID int64, ok bool) {
	names := []string{k.idParam, "book_id"}
	if k.bookFirst {
		names = []string{"book_id", k.idParam}
	}
	ids := map[string]int64{}
	for _, name := range names {
		if ids[name], ok = a.pathID(w, r, name); !ok {
			return 0, 0, false
		}
	}
	return ids[k.idParam], ids["book_id"], true
}

// addCollectionBook handles PUT /shelves/{id}/books/{book_id} and
// PUT /library/{book_id}/tags/{tag_id}: put a book on a shelf or tag it,
// adding it to the library first if it isn't there. Doing it twice
// changes nothing. 204 No Content.
func (a *API) addCollectionBook(k *collectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, bookID, ok := a.linkIDs(w, r, k)
		if !ok {
			return
		}
		u, _ := auth.UserFrom(r.Context())
		if err := k.add(r.Context(), u.ID, id, bookID); err != nil {
			a.libraryError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// removeCollectionBook handles DELETE /shelves/{id}/books/{book_id} and
// DELETE /library/{book_id}/tags/{tag_id}: take a book off a shelf or
// remove a tag from it. The book stays in the library. A book that isn't
// linked is not an error. 204 No Content.
func (a *API) removeCollectionBook(k *collectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, bookID, ok := a.linkIDs(w, r, k)
		if !ok {
			return
		}
		u, _ := auth.UserFrom(r.Context())
		if err := k.unlink(r.Context(), u.ID, id, bookID); err != nil {
			a.libraryError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
