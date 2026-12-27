package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/library"
	"github.com/bibliobud/bibliobud/internal/routing"
)

// Shelves and tags work the same way in the UI: a page that lists,
// creates, renames and deletes them, and toggles on the book page. The
// handlers here serve both and take the kind from the route table.

// kindText is how the pages and paths name a kind of collection.
type kindText struct {
	Title    string // "Shelves"
	Singular string // "shelf"
	Plural   string // "shelves"
	Path     string // its page: "/shelves"
	Unlinks  string // what deleting one does to its books
	Deleted  string // the message afterwards
	idParam  string // the path value with its id on the book page's routes
}

var kindTexts = map[library.CollectionKind]kindText{
	library.Shelf: {"Shelves", "shelf", "shelves", "/shelves", "takes all its books off it", "Shelf deleted.", "shelf_id"},
	library.Tag:   {"Tags", "tag", "tags", "/tags", "takes it off all its books", "Tag deleted.", "tag_id"},
}

// nameError turns an error from a create, rename or add-by-name into a
// message for the form, or "" if it isn't the user's mistake.
func nameError(err error, kind library.CollectionKind, name string) string {
	var verr *library.ValidationError
	switch {
	case errors.As(err, &verr):
		return fieldSentence(verr.Field, verr.Message)
	case errors.Is(err, library.ErrShelfExists) || errors.Is(err, library.ErrTagExists):
		return "You already have a " + kindTexts[kind].Singular + " called “" + strings.TrimSpace(name) + "”."
	}
	return ""
}

// collectionRow is one shelf or tag on its page, with its rename form.
type collectionRow struct {
	library.Collection
	Form  string // the rename box's value
	Error string
}

// LibraryHref is the library filtered to this shelf or tag.
func (c collectionRow) LibraryHref() string {
	if c.Kind == library.Shelf {
		return libraryFilter{Shelf: c.ID}.href()
	}
	return libraryFilter{Tag: c.ID}.href()
}

type collectionsData struct {
	Text     kindText
	Rows     []collectionRow
	Deleted  bool // one was just deleted
	NewName  string
	NewError string
}

func (s *Web) loadCollections(w http.ResponseWriter, r *http.Request, kind library.CollectionKind) (collectionsData, bool) {
	u, _ := auth.UserFrom(r.Context())
	cs, err := s.lib.Collections(r.Context(), u.ID, kind)
	if err != nil {
		s.serverError(w, r, err)
		return collectionsData{}, false
	}
	data := collectionsData{Text: kindTexts[kind]}
	for _, c := range cs {
		data.Rows = append(data.Rows, collectionRow{Collection: c, Form: c.Name})
	}
	return data, true
}

// collectionsPage serves GET /shelves and GET /tags.
func (s *Web) collectionsPage(kind library.CollectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, ok := s.loadCollections(w, r, kind)
		if !ok {
			return
		}
		data.Deleted = r.URL.Query().Get("notice") == "deleted"
		s.render(w, r, http.StatusOK, "shelves_tags", data)
	}
}

// createCollection serves POST /shelves and POST /tags.
func (s *Web) createCollection(kind library.CollectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := parseForm(w, r); err != nil {
			s.renderError(w, r, http.StatusBadRequest, "The form could not be read.")
			return
		}
		name := r.PostForm.Get("name")
		u, _ := auth.UserFrom(r.Context())
		_, err := s.lib.CreateCollection(r.Context(), u.ID, kind, name, 0)
		if msg := nameError(err, kind, name); msg != "" {
			data, ok := s.loadCollections(w, r, kind)
			if !ok {
				return
			}
			data.NewName, data.NewError = name, msg
			s.render(w, r, http.StatusUnprocessableEntity, "shelves_tags", data)
			return
		}
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		http.Redirect(w, r, kindTexts[kind].Path, http.StatusSeeOther)
	}
}

// renameCollection serves POST /shelves/{id} and POST /tags/{id}.
func (s *Web) renameCollection(kind library.CollectionKind) http.HandlerFunc {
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
		_, err := s.lib.UpdateCollection(r.Context(), u.ID, library.CollectionID{Kind: kind, ID: id}, library.CollectionPatch{Name: &name})
		if msg := nameError(err, kind, name); msg != "" {
			data, ok := s.loadCollections(w, r, kind)
			if !ok {
				return
			}
			for i := range data.Rows {
				if data.Rows[i].ID == id {
					data.Rows[i].Form, data.Rows[i].Error = name, msg
				}
			}
			s.render(w, r, http.StatusUnprocessableEntity, "shelves_tags", data)
			return
		}
		if err != nil {
			s.libraryErr(w, r, err)
			return
		}
		http.Redirect(w, r, kindTexts[kind].Path, http.StatusSeeOther)
	}
}

// deleteCollection serves POST /shelves/{id}/delete and
// POST /tags/{id}/delete. The books stay in the library.
func (s *Web) deleteCollection(kind library.CollectionKind) http.HandlerFunc {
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
		if err := s.lib.DeleteCollection(r.Context(), u.ID, library.CollectionID{Kind: kind, ID: id}); err != nil {
			s.libraryErr(w, r, err)
			return
		}
		http.Redirect(w, r, kindTexts[kind].Path+"?notice=deleted", http.StatusSeeOther)
	}
}

// addToNamed serves POST /books/{id}/shelves and POST /books/{id}/tags:
// put the book on the shelf (or tag it with the tag) of the posted name,
// creating it if needed.
func (s *Web) addToNamed(kind library.CollectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bookID, ok := s.readBookForm(w, r)
		if !ok {
			return
		}
		name := r.PostForm.Get("name")
		u, _ := auth.UserFrom(r.Context())
		_, err := s.lib.AddToNamedCollection(r.Context(), u.ID, kind, name, bookID)
		if msg := nameError(err, kind, name); msg != "" {
			data, ok := s.loadBook(w, r, bookID)
			if !ok {
				return
			}
			if kind == library.Shelf {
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
func (s *Web) toggleCollection(kind library.CollectionKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bookID, ok := s.readBookForm(w, r)
		if !ok {
			return
		}
		id, ok := s.pathID(w, r, kindTexts[kind].idParam)
		if !ok {
			return
		}
		u, _ := auth.UserFrom(r.Context())
		c := library.CollectionID{Kind: kind, ID: id}
		var err error
		switch r.PostForm.Get("on") {
		case "1":
			err = s.lib.AddToCollection(r.Context(), u.ID, c, bookID)
		case "0":
			err = s.lib.RemoveFromCollection(r.Context(), u.ID, c, bookID)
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

func toggles(all []library.Collection, on []library.Ref) []collectionToggle {
	set := map[int64]bool{}
	for _, r := range on {
		set[r.ID] = true
	}
	out := make([]collectionToggle, 0, len(all))
	for _, c := range all {
		out = append(out, collectionToggle{ID: c.ID, Name: c.Name, On: set[c.ID]})
	}
	return out
}

// loadToggles fills the book page's shelf and tag buttons.
func (s *Web) loadToggles(r *http.Request, data *bookData) error {
	u, _ := auth.UserFrom(r.Context())
	shelves, err := s.lib.Collections(r.Context(), u.ID, library.Shelf)
	if err != nil {
		return err
	}
	tags, err := s.lib.Collections(r.Context(), u.ID, library.Tag)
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
	return routing.ParseID(raw)
}
