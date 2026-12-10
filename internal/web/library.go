package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
)

// statusTab is one filter tab on the library page.
type statusTab struct {
	Label, Href string
	Current     bool
}

type libraryData struct {
	Tabs  []statusTab
	Items []library.Entry
	// Filter is the current filter; its Cursor is "".
	Filter libraryFilter
	// Shelves and Tags fill the filter form's menus.
	Shelves []collectionItem
	Tags    []collectionItem
	// Older is the link to the next page, or "" on the last page.
	Older string
}

// libraryFilter is the query of a library page link.
type libraryFilter struct {
	Status string // "", a status, or "none"
	Shelf  int64  // 0 for any
	Tag    int64  // 0 for any
	Cursor string
}

func (f libraryFilter) href() string {
	q := url.Values{}
	if f.Status != "" {
		q.Set("status", f.Status)
	}
	if f.Shelf != 0 {
		q.Set("shelf", strconv.FormatInt(f.Shelf, 10))
	}
	if f.Tag != 0 {
		q.Set("tag", strconv.FormatInt(f.Tag, 10))
	}
	if f.Cursor != "" {
		q.Set("cursor", f.Cursor)
	}
	if len(q) == 0 {
		return "/library"
	}
	return "/library?" + q.Encode()
}

// ClearHref is the library with this status filter but any shelf or tag.
func (f libraryFilter) ClearHref() string {
	return libraryFilter{Status: f.Status}.href()
}

// libraryPage serves GET /library?status=&shelf=&tag=&cursor=: the
// user's books, newest first, filtered by status, shelf and tag. An empty
// shelf or tag (from the filter form's "Any") means no filter.
func (s *Web) libraryPage(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	q := r.URL.Query()
	f := libraryFilter{Status: q.Get("status")}
	shelf, ok1 := parseFilterID(q.Get("shelf"))
	tag, ok2 := parseFilterID(q.Get("tag"))
	if !ok1 || !ok2 {
		s.renderError(w, r, http.StatusBadRequest, "That library filter or page link isn't valid.")
		return
	}
	f.Shelf, f.Tag = shelf, tag
	items, next, err := s.lib.List(r.Context(), u.ID, library.ListOptions{
		Status: f.Status, Shelf: f.Shelf, Tag: f.Tag, Cursor: q.Get("cursor"),
	})
	var verr *library.ValidationError
	switch {
	case errors.As(err, &verr) || errors.Is(err, library.ErrInvalidCursor):
		s.renderError(w, r, http.StatusBadRequest, "That library filter or page link isn't valid.")
		return
	case errors.Is(err, library.ErrShelfNotFound) || errors.Is(err, library.ErrTagNotFound):
		s.notFound(w, r)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}

	data := libraryData{Items: items, Filter: f}
	if data.Shelves, err = s.shelfKind().list(r.Context(), u.ID); err != nil {
		s.serverError(w, r, err)
		return
	}
	if data.Tags, err = s.tagKind().list(r.Context(), u.ID); err != nil {
		s.serverError(w, r, err)
		return
	}
	tabs := []struct{ value, label string }{{"", "All"}}
	for _, st := range library.Statuses {
		tabs = append(tabs, struct{ value, label string }{string(st), st.Label()})
	}
	tabs = append(tabs, struct{ value, label string }{library.StatusFilterNone, "No status"})
	for _, t := range tabs {
		tf := f
		tf.Status = t.value
		data.Tabs = append(data.Tabs, statusTab{Label: t.label, Href: tf.href(), Current: t.value == f.Status})
	}
	if next != "" {
		nf := f
		nf.Cursor = next
		data.Older = nf.href()
	}
	s.render(w, r, http.StatusOK, "library", data)
}

// entryForm holds the values of the entry form, to show them again with
// errors.
type entryForm struct {
	Rating     string
	StartedOn  string
	FinishedOn string
	Notes      string
}

// copyForm holds the values of a copy form.
type copyForm struct {
	Format     string
	Condition  string
	Signed     bool
	AcquiredOn string
	Notes      string
}

// copyView is one copy form: an existing copy's edit form (ID > 0) or
// the "add a copy" form (ID 0).
type copyView struct {
	ID         int64
	Prefix     string // makes the form's element ids unique
	Form       copyForm
	Errors     fieldErrors
	Formats    []string
	Conditions []string
}

func newCopyView(id int64, form copyForm) copyView {
	prefix := "new-copy"
	if id != 0 {
		prefix = "copy-" + strconv.FormatInt(id, 10)
	}
	return copyView{ID: id, Prefix: prefix, Form: form, Formats: library.Formats, Conditions: library.Conditions}
}

type bookData struct {
	Book      books.Book
	Notice    string // "added" or "exists", after the add-book form
	InLibrary bool
	Entry     library.Detail

	Statuses []library.Status
	Ratings  []int

	// Form state for the entry and copies sections, with errors keyed by
	// field name.
	EntryForm   entryForm
	EntryErrors fieldErrors
	CopyViews   []copyView
	NewCopy     copyView

	// The shelves-tags section: every shelf and tag of the user, marked
	// on when the book has it, and the "new shelf" and "new tag" boxes.
	ShelfToggles []collectionToggle
	TagToggles   []collectionToggle
	NewShelf     string
	ShelfError   string
	NewTag       string
	TagError     string
}

// loadBook builds the book page data for the signed-in user. It writes
// the 404 page and returns false if the book doesn't exist.
func (s *Web) loadBook(w http.ResponseWriter, r *http.Request, bookID int64) (bookData, bool) {
	u, _ := auth.UserFrom(r.Context())
	data := bookData{
		Statuses: library.Statuses, Ratings: []int{1, 2, 3, 4, 5},
		NewCopy: newCopyView(0, copyForm{}),
	}
	var err error
	data.Book, err = s.books.ByID(r.Context(), bookID)
	if errors.Is(err, books.ErrNotFound) {
		s.notFound(w, r)
		return data, false
	}
	if err != nil {
		s.serverError(w, r, err)
		return data, false
	}
	d, err := s.lib.Get(r.Context(), u.ID, bookID)
	switch {
	case errors.Is(err, library.ErrNotInLibrary):
		return data, true
	case err != nil:
		s.serverError(w, r, err)
		return data, false
	default:
		data.InLibrary = true
		data.Entry = d
		data.EntryForm = entryForm{
			StartedOn: d.StartedOn, FinishedOn: d.FinishedOn, Notes: d.Notes,
		}
		if d.Rating != 0 {
			data.EntryForm.Rating = strconv.Itoa(d.Rating)
		}
		for _, c := range d.Copies {
			data.CopyViews = append(data.CopyViews, newCopyView(c.ID, copyForm{
				Format: c.Format, Condition: c.Condition, Signed: c.Signed,
				AcquiredOn: c.AcquiredOn, Notes: c.Notes,
			}))
		}
		if err := s.loadToggles(r, &data); err != nil {
			s.serverError(w, r, err)
			return data, false
		}
		return data, true
	}
}

// pathID parses the positive integer path value name in canonical form.
// On failure it writes the 404 page and returns false.
func (s *Web) pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	raw := r.PathValue(name)
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != raw {
		s.notFound(w, r)
		return 0, false
	}
	return id, true
}

// bookPage serves GET /books/{id}: the book, and if it is in the user's
// library, its status, rating, dates, notes and copies. ?notice=added or
// exists shows a banner after the add-book form.
//
// It also serves GET /books/new, the add-book form: a separate
// "GET /books/new" route would clash in ServeMux with the method-less 405
// fallback for /books/{id}.
func (s *Web) bookPage(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("id") == "new" {
		s.newBookPage(w, r)
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	data, ok := s.loadBook(w, r, id)
	if !ok {
		return
	}
	switch n := r.URL.Query().Get("notice"); n {
	case "added", "exists":
		data.Notice = n
	}
	s.render(w, r, http.StatusOK, "book", data)
}

// afterBookPost finishes a successful POST to a book page section. A
// plain form submission is redirected back to the book page; an HTMX
// request gets the fresh section to swap in.
func (s *Web) afterBookPost(w http.ResponseWriter, r *http.Request, bookID int64, block string) {
	if !isFragment(r) {
		http.Redirect(w, r, bookURL(bookID), http.StatusSeeOther)
		return
	}
	data, ok := s.loadBook(w, r, bookID)
	if !ok {
		return
	}
	if !data.InLibrary {
		// Removed meanwhile (another tab): reload the whole page rather
		// than swap in forms for a book that isn't in the library.
		w.Header().Set("HX-Redirect", bookURL(bookID))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.renderBlock(w, r, http.StatusOK, "book", block, data)
}

// bookFormError shows a book page section again with field errors: the
// whole page for a plain form, or just the section for HTMX.
func (s *Web) bookFormError(w http.ResponseWriter, r *http.Request, data bookData, block string) {
	if isFragment(r) {
		s.renderBlock(w, r, http.StatusUnprocessableEntity, "book", block, data)
		return
	}
	s.render(w, r, http.StatusUnprocessableEntity, "book", data)
}

// readBookForm parses the form and the book id of a POST under
// /books/{id}. It writes an error page and returns false on failure.
func (s *Web) readBookForm(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return 0, false
	}
	if err := parseForm(w, r); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "The form could not be read.")
		return 0, false
	}
	return id, true
}

// libraryErr handles an error from a library write: a missing book,
// copy, shelf or tag gets the 404 page, anything else the 500 page.
func (s *Web) libraryErr(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, library.ErrBookNotFound) || errors.Is(err, library.ErrNotInLibrary) || errors.Is(err, library.ErrCopyNotFound) ||
		errors.Is(err, library.ErrShelfNotFound) || errors.Is(err, library.ErrTagNotFound) {
		s.notFound(w, r)
		return
	}
	s.serverError(w, r, err)
}

// addToLibrary serves POST /books/{id}/library. Adding a book that is
// already there changes nothing.
func (s *Web) addToLibrary(w http.ResponseWriter, r *http.Request) {
	id, ok := s.readBookForm(w, r)
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if _, _, err := s.lib.Add(r.Context(), u.ID, id); err != nil {
		s.libraryErr(w, r, err)
		return
	}
	http.Redirect(w, r, bookURL(id), http.StatusSeeOther)
}

// removeFromLibrary serves POST /books/{id}/library/delete: a hard
// delete of the entry with its copies, shelf entries and tags.
func (s *Web) removeFromLibrary(w http.ResponseWriter, r *http.Request) {
	id, ok := s.readBookForm(w, r)
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	err := s.lib.Remove(r.Context(), u.ID, id)
	if err != nil && !errors.Is(err, library.ErrNotInLibrary) {
		s.serverError(w, r, err)
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/library")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/library", http.StatusSeeOther)
}

// updateEntry serves POST /books/{id}/entry. It changes only the fields
// the form posted (status, rating, started_on, finished_on, notes), so
// the status buttons and the details form can be separate forms. It adds
// the book to the library if it isn't there.
func (s *Web) updateEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := s.readBookForm(w, r)
	if !ok {
		return
	}
	f := r.PostForm
	var p library.Patch
	form := entryForm{Rating: f.Get("rating"), StartedOn: f.Get("started_on"), FinishedOn: f.Get("finished_on"), Notes: f.Get("notes")}
	if f.Has("status") {
		st := library.Status(f.Get("status"))
		p.Status = &st
	}
	if f.Has("rating") {
		rating := 0
		if v := strings.TrimSpace(form.Rating); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				n = -1 // reported by Validate as out of range
			}
			rating = n
		}
		p.Rating = &rating
	}
	if f.Has("started_on") {
		p.StartedOn = &form.StartedOn
	}
	if f.Has("finished_on") {
		p.FinishedOn = &form.FinishedOn
	}
	if f.Has("notes") {
		form.Notes = strings.ReplaceAll(form.Notes, "\r\n", "\n")
		p.Notes = &form.Notes
	}

	u, _ := auth.UserFrom(r.Context())
	_, _, err := s.lib.Update(r.Context(), u.ID, id, p)
	var verr *library.ValidationError
	if errors.As(err, &verr) {
		data, ok := s.loadBook(w, r, id)
		if !ok {
			return
		}
		// Show what was posted, and the stored values for the rest, so a
		// later Save doesn't clear fields this form didn't send.
		if f.Has("rating") {
			data.EntryForm.Rating = form.Rating
		}
		if f.Has("started_on") {
			data.EntryForm.StartedOn = form.StartedOn
		}
		if f.Has("finished_on") {
			data.EntryForm.FinishedOn = form.FinishedOn
		}
		if f.Has("notes") {
			data.EntryForm.Notes = form.Notes
		}
		data.EntryErrors = fieldErrors{verr.Field: libraryMessage(verr)}
		s.bookFormError(w, r, data, "entry")
		return
	}
	if err != nil {
		s.libraryErr(w, r, err)
		return
	}
	s.afterBookPost(w, r, id, "entry")
}

// libraryMessage turns a validation error into a sentence for a form.
func libraryMessage(e *library.ValidationError) string {
	label := map[string]string{
		"status":      "Status",
		"rating":      "Rating",
		"started_on":  "Start date",
		"finished_on": "Finish date",
		"acquired_on": "Date acquired",
		"notes":       "Notes",
		"format":      "Format",
		"condition":   "Condition",
		"name":        "Name",
	}[e.Field]
	if label == "" {
		label = e.Field
	}
	return label + " " + e.Message + "."
}

func readCopyForm(f url.Values) copyForm {
	return copyForm{
		Format:     f.Get("format"),
		Condition:  f.Get("condition"),
		Signed:     f.Get("signed") != "",
		AcquiredOn: f.Get("acquired_on"),
		Notes:      strings.ReplaceAll(f.Get("notes"), "\r\n", "\n"),
	}
}

// addCopy serves POST /books/{id}/copies. It adds the book to the
// library if it isn't there.
func (s *Web) addCopy(w http.ResponseWriter, r *http.Request) {
	id, ok := s.readBookForm(w, r)
	if !ok {
		return
	}
	form := readCopyForm(r.PostForm)
	u, _ := auth.UserFrom(r.Context())
	_, err := s.lib.AddCopy(r.Context(), u.ID, id, library.CopyInput{
		Format: form.Format, Condition: form.Condition, Signed: form.Signed,
		AcquiredOn: form.AcquiredOn, Notes: form.Notes,
	})
	var verr *library.ValidationError
	if errors.As(err, &verr) {
		data, ok := s.loadBook(w, r, id)
		if !ok {
			return
		}
		data.NewCopy.Form = form
		data.NewCopy.Errors = fieldErrors{verr.Field: libraryMessage(verr)}
		s.bookFormError(w, r, data, "copies")
		return
	}
	if err != nil {
		s.libraryErr(w, r, err)
		return
	}
	s.afterBookPost(w, r, id, "copies")
}

// bookCopy reads the book and copy ids of a request under
// /books/{id}/copies/{copy_id} and checks that the copy is the user's
// and is of that book. It writes the 404 page and returns false if not.
func (s *Web) bookCopy(w http.ResponseWriter, r *http.Request) (bookID, copyID int64, ok bool) {
	if bookID, ok = s.readBookForm(w, r); !ok {
		return 0, 0, false
	}
	if copyID, ok = s.pathID(w, r, "copy_id"); !ok {
		return 0, 0, false
	}
	u, _ := auth.UserFrom(r.Context())
	c, err := s.lib.Copy(r.Context(), u.ID, copyID)
	if err == nil && c.BookID != bookID {
		err = library.ErrCopyNotFound
	}
	if err != nil {
		s.libraryErr(w, r, err)
		return 0, 0, false
	}
	return bookID, copyID, true
}

// updateCopy serves POST /books/{id}/copies/{copy_id}. The edit form
// posts every field of the copy.
func (s *Web) updateCopy(w http.ResponseWriter, r *http.Request) {
	bookID, copyID, ok := s.bookCopy(w, r)
	if !ok {
		return
	}
	form := readCopyForm(r.PostForm)
	u, _ := auth.UserFrom(r.Context())
	_, err := s.lib.UpdateCopy(r.Context(), u.ID, copyID, library.CopyPatch{
		Format: &form.Format, Condition: &form.Condition, Signed: &form.Signed,
		AcquiredOn: &form.AcquiredOn, Notes: &form.Notes,
	})
	var verr *library.ValidationError
	if errors.As(err, &verr) {
		data, ok := s.loadBook(w, r, bookID)
		if !ok {
			return
		}
		for i := range data.CopyViews {
			if data.CopyViews[i].ID == copyID {
				data.CopyViews[i].Form = form
				data.CopyViews[i].Errors = fieldErrors{verr.Field: libraryMessage(verr)}
			}
		}
		s.bookFormError(w, r, data, "copies")
		return
	}
	if err != nil {
		s.libraryErr(w, r, err)
		return
	}
	s.afterBookPost(w, r, bookID, "copies")
}

// deleteCopy serves POST /books/{id}/copies/{copy_id}/delete. The book
// stays in the library.
func (s *Web) deleteCopy(w http.ResponseWriter, r *http.Request) {
	bookID, copyID, ok := s.bookCopy(w, r)
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := s.lib.DeleteCopy(r.Context(), u.ID, copyID); err != nil {
		s.libraryErr(w, r, err)
		return
	}
	s.afterBookPost(w, r, bookID, "copies")
}
