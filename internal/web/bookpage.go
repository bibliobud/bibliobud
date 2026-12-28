// Book page: GET /books/{id}, adding and removing the book from the
// library, and its entry form. The copies section is in copies.go and the
// shelves-tags section in shelves_tags.go; pathID and libraryErr here are
// shared by both.

package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
	"github.com/bibliobud/bibliobud/internal/routing"
)

// entryForm holds the values of the entry form, to show them again with
// errors.
type entryForm struct {
	Rating     string
	Reading    int64 // the reading that the dates are of, 0 for a new one
	StartedOn  string
	FinishedOn string
	Notes      string
}

type bookData struct {
	Book      books.Book
	Notice    string // which message to show at the top, or ""; see bookPage
	Scanned   bool   // came from the scan page: offer "Scan another"
	InLibrary bool
	Entry     library.Detail

	// The answer box, and what the user can do about other editions.
	Answer   answer
	Matches  []matchView
	MayLink  bool         // show "Same book"
	Confirm  bool         // "Same book" opens the owner's page first; see owner.go
	Editions []books.Book // every edition of the book, this one included
	// ChooseURL lists the editions that Open Library has of the book, or "".
	ChooseURL string
	// Separate offers the owner to give this edition a book of its own.
	Separate bool

	Statuses []library.Status
	Ratings  []library.Rating // see ratingChoices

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

// LinkMatches reports whether the answer offers to link the book to its
// likely matches.
func (d bookData) LinkMatches() bool { return d.MayLink && len(d.Matches) > 0 }

// LastCopy is the newest copy, which the "copy-added" block shows, or none
// if it was deleted again meanwhile.
func (d bookData) LastCopy() []copyView {
	return d.CopyViews[max(0, len(d.CopyViews)-1):]
}

// loadBook builds the book page data for the signed-in user. It writes
// the 404 page and returns false if the book doesn't exist.
func (s *Web) loadBook(w http.ResponseWriter, r *http.Request, bookID int64) (bookData, bool) {
	u, _ := auth.UserFrom(r.Context())
	data := bookData{
		Statuses: library.Statuses, Ratings: ratingChoices(0),
		NewCopy: newCopyView(bookID, 0, copyForm{}),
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
	data.Scanned = fromScan(r)
	if b := data.Book; b.OpenLibraryWork != "" {
		data.ChooseURL = pickEditionURL(b.OpenLibraryWork, b.Title, b.Authors, "", false)
	}
	d, err := s.lib.Get(r.Context(), u.ID, bookID)
	switch {
	case errors.Is(err, library.ErrNotInLibrary):
		if err := s.loadEditions(r, &data); err != nil {
			s.serverError(w, r, err)
			return data, false
		}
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
		if len(d.Readings) > 0 {
			data.EntryForm.Reading = d.Readings[0].ID
		}
		if d.Rating != 0 {
			data.EntryForm.Rating = fmt.Sprint(d.Rating)
			data.Ratings = ratingChoices(d.Rating)
		}
		if err := s.loadEditions(r, &data); err != nil {
			s.serverError(w, r, err)
			return data, false
		}
		for _, c := range d.Copies {
			v := newCopyView(bookID, c.ID, copyForm{
				Edition: strconv.FormatInt(c.BookID, 10),
				Format:  c.Format, Condition: c.Condition, Signed: c.Signed,
				AcquiredOn: c.AcquiredOn, Notes: c.Notes,
			})
			v.Name = copiesText([]library.Copy{c}, data.Editions)
			if len(data.Editions) > 1 {
				v.Editions = data.Editions
			}
			data.CopyViews = append(data.CopyViews, v)
		}
		data.NewCopy.OneOfMany = len(data.Editions) > 1
		if err := s.loadToggles(r, &data); err != nil {
			s.serverError(w, r, err)
			return data, false
		}
		return data, true
	}
}

// sourceLabel is a books.source value for people to read. Import sources
// are named by their importers, so a new one needs no change here. An
// unknown source is shown as stored.
func (s *Web) sourceLabel(source string) string {
	switch source {
	case books.SourceOpenLibrary:
		return "Open Library"
	case books.SourceManual:
		return "Added by hand"
	}
	for _, src := range s.imp.Sources() {
		if src.BookSource == source {
			return src.Label + " import"
		}
	}
	return source
}

// pathID parses the id in path value name (see routing.ParseID). On
// failure it writes the 404 page and returns false.
func (s *Web) pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, ok := routing.ParseID(r.PathValue(name))
	if !ok {
		s.notFound(w, r)
		return 0, false
	}
	return id, true
}

// bookPage serves GET /books/{id}: the book, and if it is in the user's
// library, its status, rating, dates, notes and copies. ?notice= shows a
// banner: added or exists after the add-book form, saved after an edit made
// without HTMX, copy-deleted likewise, and bought, shown, linked, joined or
// separated after the buttons in editions.go and owner.go.
func (s *Web) bookPage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	data, ok := s.loadBook(w, r, id)
	if !ok {
		return
	}
	switch n := r.URL.Query().Get("notice"); n {
	case "added", "exists", "saved", "bought", "shown", "linked", "joined", "separated", "copy-deleted":
		data.Notice = n
	}
	s.render(w, r, http.StatusOK, "book", data)
}

// afterBookPost finishes a successful POST to a book page section. A
// plain form submission is redirected back to the book page, which says
// "Saved."; an HTMX request gets the fresh section, and the form takes its
// own part out of it (see book.html).
func (s *Web) afterBookPost(w http.ResponseWriter, r *http.Request, bookID int64, block string) {
	if !isFragment(r) {
		http.Redirect(w, r, bookPageURL(r, bookID, "saved"), http.StatusSeeOther)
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
	if errors.Is(err, library.ErrBookNotFound) || errors.Is(err, library.ErrNotInLibrary) ||
		errors.Is(err, library.ErrReadingNotFound) || errors.Is(err, library.ErrCopyNotFound) ||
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
	http.Redirect(w, r, bookPageURL(r, id, ""), http.StatusSeeOther)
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
	http.Redirect(w, r, "/library?notice=removed", http.StatusSeeOther)
}

// ratingChoices are the ratings to choose from: every half, and the current
// one if it is something else, such as 3.7. Without that, saving the form's
// other fields would clear it.
func ratingChoices(current library.Rating) []library.Rating {
	var choices []library.Rating
	for r := library.Rating(0.5); r <= library.MaxRating; r += 0.5 {
		choices = append(choices, r)
	}
	i, found := slices.BinarySearch(choices, current)
	if current != 0 && !found {
		choices = slices.Insert(choices, i, current)
	}
	return choices
}

// readEntryForm copies the entry fields that f posted (rating, reading,
// started_on, finished_on, notes) into form and returns a Patch of just
// the posted fields, status included. Fields f didn't post are left
// alone in both.
func readEntryForm(f url.Values, form *entryForm) library.Patch {
	var p library.Patch
	if f.Has("status") {
		st := library.Status(f.Get("status"))
		p.Status = &st
	}
	if f.Has("rating") {
		form.Rating = f.Get("rating")
		var rating library.Rating
		if v := strings.TrimSpace(form.Rating); v != "" {
			n, err := strconv.ParseFloat(v, 64)
			if err != nil {
				n = -1 // reported by Validate as out of range
			}
			rating = library.Rating(n)
		}
		p.Rating = &rating
	}
	if f.Has("reading") {
		id, err := strconv.ParseInt(f.Get("reading"), 10, 64)
		if err != nil {
			id = -1 // no such reading
		}
		form.Reading, p.Reading = id, &id
	}
	if f.Has("started_on") {
		v := f.Get("started_on")
		form.StartedOn, p.StartedOn = v, &v
	}
	if f.Has("finished_on") {
		v := f.Get("finished_on")
		form.FinishedOn, p.FinishedOn = v, &v
	}
	if f.Has("notes") {
		v := strings.ReplaceAll(f.Get("notes"), "\r\n", "\n")
		form.Notes, p.Notes = v, &v
	}
	return p
}

// updateEntry serves POST /books/{id}/entry. It changes only the fields
// the form posted (status, rating, reading, started_on, finished_on, notes), so
// the status buttons and the details form can be separate forms. It adds
// the book to the library if it isn't there.
func (s *Web) updateEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := s.readBookForm(w, r)
	if !ok {
		return
	}
	p := readEntryForm(r.PostForm, &entryForm{})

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
		readEntryForm(r.PostForm, &data.EntryForm)
		if p.Rating != nil && p.Rating.Valid() {
			data.Ratings = ratingChoices(*p.Rating)
		}
		data.EntryErrors = fieldErrors{verr.Field: fieldSentence(verr.Field, verr.Message)}
		s.bookFormError(w, r, data, "entry")
		return
	}
	if err != nil {
		s.libraryErr(w, r, err)
		return
	}
	s.afterBookPost(w, r, id, "entry-changed")
}
