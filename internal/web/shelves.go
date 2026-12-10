package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/library"
)

// Shelves and tags work the same way in the UI: a page that lists,
// creates, renames and deletes them, and toggles on the book page. A
// collectionKind holds what differs.

// collectionItem is a shelf or tag as the pages show it.
type collectionItem struct {
	ID        int64
	Name      string
	BookCount int
}

type collectionKind struct {
	Title    string // "Shelves"
	Singular string // "shelf"
	Plural   string // "shelves"
	Base     string // "/shelves"
	Param    string // library filter and path value prefix: "shelf"

	list     func(ctx context.Context, userID int64) ([]collectionItem, error)
	create   func(ctx context.Context, userID int64, name string) error
	rename   func(ctx context.Context, userID, id int64, name string) error
	remove   func(ctx context.Context, userID, id int64) error
	addNamed func(ctx context.Context, userID, bookID int64, name string) error
	add      func(ctx context.Context, userID, bookID, id int64) error
	unlink   func(ctx context.Context, userID, bookID, id int64) error
	exists   error
}

func (s *Web) shelfKind() *collectionKind {
	return &collectionKind{
		Title: "Shelves", Singular: "shelf", Plural: "shelves", Base: "/shelves", Param: "shelf",
		list: func(ctx context.Context, uid int64) ([]collectionItem, error) {
			ss, err := s.lib.Shelves(ctx, uid)
			out := make([]collectionItem, 0, len(ss))
			for _, sh := range ss {
				out = append(out, collectionItem{sh.ID, sh.Name, sh.BookCount})
			}
			return out, err
		},
		create: func(ctx context.Context, uid int64, name string) error {
			_, err := s.lib.CreateShelf(ctx, uid, library.ShelfInput{Name: name})
			return err
		},
		rename: func(ctx context.Context, uid, id int64, name string) error {
			_, err := s.lib.UpdateShelf(ctx, uid, id, library.ShelfPatch{Name: &name})
			return err
		},
		remove: s.lib.DeleteShelf,
		addNamed: func(ctx context.Context, uid, bookID int64, name string) error {
			_, err := s.lib.AddToShelfNamed(ctx, uid, bookID, name)
			return err
		},
		add: func(ctx context.Context, uid, bookID, id int64) error {
			return s.lib.AddToShelf(ctx, uid, id, bookID)
		},
		unlink: func(ctx context.Context, uid, bookID, id int64) error {
			return s.lib.RemoveFromShelf(ctx, uid, id, bookID)
		},
		exists: library.ErrShelfExists,
	}
}

func (s *Web) tagKind() *collectionKind {
	return &collectionKind{
		Title: "Tags", Singular: "tag", Plural: "tags", Base: "/tags", Param: "tag",
		list: func(ctx context.Context, uid int64) ([]collectionItem, error) {
			ts, err := s.lib.Tags(ctx, uid)
			out := make([]collectionItem, 0, len(ts))
			for _, t := range ts {
				out = append(out, collectionItem{t.ID, t.Name, t.BookCount})
			}
			return out, err
		},
		create: func(ctx context.Context, uid int64, name string) error {
			_, err := s.lib.CreateTag(ctx, uid, name)
			return err
		},
		rename: func(ctx context.Context, uid, id int64, name string) error {
			_, err := s.lib.RenameTag(ctx, uid, id, name)
			return err
		},
		remove: s.lib.DeleteTag,
		addNamed: func(ctx context.Context, uid, bookID int64, name string) error {
			_, err := s.lib.TagBookNamed(ctx, uid, bookID, name)
			return err
		},
		add:    s.lib.TagBook,
		unlink: s.lib.UntagBook,
		exists: library.ErrTagExists,
	}
}

// nameError turns an error from a create, rename or add-by-name into a
// message for the form, or "" if it isn't the user's mistake.
func (k *collectionKind) nameError(err error, name string) string {
	var verr *library.ValidationError
	switch {
	case errors.As(err, &verr):
		return fieldSentence(verr.Field, verr.Message)
	case errors.Is(err, k.exists):
		return "You already have a " + k.Singular + " called “" + strings.TrimSpace(name) + "”."
	}
	return ""
}

// collectionRow is one shelf or tag on its page, with its rename form.
type collectionRow struct {
	collectionItem
	Form  string // the rename box's value
	Error string
}

type collectionsData struct {
	Kind     *collectionKind
	Rows     []collectionRow
	NewName  string
	NewError string
}

// LibraryHref is the library filtered to this shelf or tag.
func (d collectionsData) LibraryHref(id int64) string {
	f := libraryFilter{}
	if d.Kind.Param == "shelf" {
		f.Shelf = id
	} else {
		f.Tag = id
	}
	return f.href()
}

func (s *Web) loadCollections(w http.ResponseWriter, r *http.Request, k *collectionKind) (collectionsData, bool) {
	u, _ := auth.UserFrom(r.Context())
	items, err := k.list(r.Context(), u.ID)
	if err != nil {
		s.serverError(w, r, err)
		return collectionsData{}, false
	}
	data := collectionsData{Kind: k}
	for _, it := range items {
		data.Rows = append(data.Rows, collectionRow{collectionItem: it, Form: it.Name})
	}
	return data, true
}

// collectionsPage serves GET /shelves and GET /tags.
func (s *Web) collectionsPage(k *collectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, ok := s.loadCollections(w, r, k)
		if !ok {
			return
		}
		s.render(w, r, http.StatusOK, "collections", data)
	}
}

// createCollection serves POST /shelves and POST /tags.
func (s *Web) createCollection(k *collectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := parseForm(w, r); err != nil {
			s.renderError(w, r, http.StatusBadRequest, "The form could not be read.")
			return
		}
		name := r.PostForm.Get("name")
		u, _ := auth.UserFrom(r.Context())
		err := k.create(r.Context(), u.ID, name)
		if msg := k.nameError(err, name); msg != "" {
			data, ok := s.loadCollections(w, r, k)
			if !ok {
				return
			}
			data.NewName, data.NewError = name, msg
			s.render(w, r, http.StatusUnprocessableEntity, "collections", data)
			return
		}
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		http.Redirect(w, r, k.Base, http.StatusSeeOther)
	}
}

// renameCollection serves POST /shelves/{id} and POST /tags/{id}.
func (s *Web) renameCollection(k *collectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.pathID(w, r, "id")
		if !ok {
			return
		}
		if err := parseForm(w, r); err != nil {
			s.renderError(w, r, http.StatusBadRequest, "The form could not be read.")
			return
		}
		name := r.PostForm.Get("name")
		u, _ := auth.UserFrom(r.Context())
		err := k.rename(r.Context(), u.ID, id, name)
		if msg := k.nameError(err, name); msg != "" {
			data, ok := s.loadCollections(w, r, k)
			if !ok {
				return
			}
			for i := range data.Rows {
				if data.Rows[i].ID == id {
					data.Rows[i].Form, data.Rows[i].Error = name, msg
				}
			}
			s.render(w, r, http.StatusUnprocessableEntity, "collections", data)
			return
		}
		if err != nil {
			s.libraryErr(w, r, err)
			return
		}
		http.Redirect(w, r, k.Base, http.StatusSeeOther)
	}
}

// deleteCollection serves POST /shelves/{id}/delete and
// POST /tags/{id}/delete. The books stay in the library.
func (s *Web) deleteCollection(k *collectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.pathID(w, r, "id")
		if !ok {
			return
		}
		if err := parseForm(w, r); err != nil {
			s.renderError(w, r, http.StatusBadRequest, "The form could not be read.")
			return
		}
		u, _ := auth.UserFrom(r.Context())
		if err := k.remove(r.Context(), u.ID, id); err != nil {
			s.libraryErr(w, r, err)
			return
		}
		if r.Header.Get("HX-Request") == "true" {
			w.Header().Set("HX-Redirect", k.Base)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, k.Base, http.StatusSeeOther)
	}
}

// addToNamed serves POST /books/{id}/shelves and POST /books/{id}/tags:
// put the book on the shelf (or tag it with the tag) of the posted name,
// creating it if needed.
func (s *Web) addToNamed(k *collectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bookID, ok := s.readBookForm(w, r)
		if !ok {
			return
		}
		name := r.PostForm.Get("name")
		u, _ := auth.UserFrom(r.Context())
		err := k.addNamed(r.Context(), u.ID, bookID, name)
		if msg := k.nameError(err, name); msg != "" {
			data, ok := s.loadBook(w, r, bookID)
			if !ok {
				return
			}
			if k.Param == "shelf" {
				data.NewShelf, data.ShelfError = name, msg
			} else {
				data.NewTag, data.TagError = name, msg
			}
			s.bookFormError(w, r, data, "shelves-tags")
			return
		}
		if err != nil {
			s.libraryErr(w, r, err)
			return
		}
		s.afterBookPost(w, r, bookID, "shelves-tags")
	}
}

// toggleCollection serves POST /books/{id}/shelves/{shelf_id} and
// POST /books/{id}/tags/{tag_id}. The form posts the wanted state,
// on=1 or on=0, so submitting twice does the same thing twice.
func (s *Web) toggleCollection(k *collectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bookID, ok := s.readBookForm(w, r)
		if !ok {
			return
		}
		id, ok := s.pathID(w, r, k.Param+"_id")
		if !ok {
			return
		}
		u, _ := auth.UserFrom(r.Context())
		var err error
		switch r.PostForm.Get("on") {
		case "1":
			err = k.add(r.Context(), u.ID, bookID, id)
		case "0":
			err = k.unlink(r.Context(), u.ID, bookID, id)
		default:
			s.renderError(w, r, http.StatusBadRequest, "The form could not be read.")
			return
		}
		if err != nil {
			s.libraryErr(w, r, err)
			return
		}
		s.afterBookPost(w, r, bookID, "shelves-tags")
	}
}

// collectionToggle is one shelf or tag button on the book page.
type collectionToggle struct {
	ID   int64
	Name string
	On   bool
}

// toggleSet is the data of the "collection-toggles" template: the shelf
// or tag buttons of one book and the box to add a new one. Build it with
// the toggleSet template function.
type toggleSet struct {
	BookID   int64
	Path     string // "shelves" or "tags", under /books/{id}/
	Legend   string
	Singular string
	Toggles  []collectionToggle
	NewName  string
	Error    string
}

func newToggleSet(bookID int64, path, legend, singular string, toggles []collectionToggle, newName, err string) toggleSet {
	return toggleSet{bookID, path, legend, singular, toggles, newName, err}
}

func toggles(items []collectionItem, on []library.Ref) []collectionToggle {
	set := map[int64]bool{}
	for _, r := range on {
		set[r.ID] = true
	}
	out := make([]collectionToggle, 0, len(items))
	for _, it := range items {
		out = append(out, collectionToggle{ID: it.ID, Name: it.Name, On: set[it.ID]})
	}
	return out
}

// loadToggles fills the book page's shelf and tag buttons.
func (s *Web) loadToggles(r *http.Request, data *bookData) error {
	u, _ := auth.UserFrom(r.Context())
	shelves, err := s.shelfKind().list(r.Context(), u.ID)
	if err != nil {
		return err
	}
	tags, err := s.tagKind().list(r.Context(), u.ID)
	if err != nil {
		return err
	}
	data.ShelfToggles = toggles(shelves, data.Entry.Shelves)
	data.TagToggles = toggles(tags, data.Entry.Tags)
	return nil
}

// parseFilterID reads an optional shelf or tag id from the library page's
// query: "" or absent means no filter.
func parseFilterID(raw string) (int64, bool) {
	if raw == "" {
		return 0, true
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != raw {
		return 0, false
	}
	return id, true
}
