// Copies section of the book page: POST /books/{id}/copies and
// /books/{id}/copies/{copy_id}[/delete].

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
	"github.com/bibliobud/bibliobud/internal/routing"
)

// copyForm holds the values of a copy form.
type copyForm struct {
	Edition    string // book id; only an existing copy's form has it
	Format     string
	Condition  string
	Signed     bool
	AcquiredOn string
	Notes      string
}

// copyView is one copy form: an existing copy's edit form (ID > 0) or
// the "add a copy" form (ID 0).
type copyView struct {
	BookID     int64
	ID         int64
	Prefix     string // makes the form's element ids unique
	Name       string // the stored copy, "hardcover, Ace 1965", in its delete text
	Form       copyForm
	Errors     fieldErrors
	Formats    []string
	Conditions []string
	Editions   []books.Book // to choose from, if the book has several
	OneOfMany  bool         // the "add a copy" form of a book with several editions
}

func newCopyView(bookID, id int64, form copyForm) copyView {
	prefix := "new-copy"
	if id != 0 {
		prefix = "copy-" + strconv.FormatInt(id, 10)
	}
	return copyView{BookID: bookID, ID: id, Prefix: prefix, Form: form, Formats: library.Formats, Conditions: library.Conditions}
}

func readCopyForm(f url.Values) copyForm {
	return copyForm{
		Edition:    f.Get("book_id"),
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
		data.NewCopy.Errors = fieldErrors{verr.Field: fieldSentence(verr.Field, verr.Message)}
		s.bookFormError(w, r, data, "copies")
		return
	}
	if err != nil {
		s.libraryErr(w, r, err)
		return
	}
	s.afterBookPost(w, r, id, "copy-added")
}

// bookCopy reads the book and copy ids of a request under
// /books/{id}/copies/{copy_id} and checks that the copy is the user's
// and is of that book, in any edition. It writes the 404 page and returns false if not.
func (s *Web) bookCopy(w http.ResponseWriter, r *http.Request) (bookID, copyID int64, ok bool) {
	if bookID, ok = s.readBookForm(w, r); !ok {
		return 0, 0, false
	}
	if copyID, ok = s.pathID(w, r, "copy_id"); !ok {
		return 0, 0, false
	}
	u, _ := auth.UserFrom(r.Context())
	c, err := s.lib.Copy(r.Context(), u.ID, copyID)
	if err == nil {
		var b books.Book
		b, err = s.books.ByID(r.Context(), bookID)
		if errors.Is(err, books.ErrNotFound) || err == nil && b.WorkID != c.WorkID {
			err = library.ErrCopyNotFound
		}
	}
	if err != nil {
		s.libraryErr(w, r, err)
		return 0, 0, false
	}
	return bookID, copyID, true
}

// updateCopy serves POST /books/{id}/copies/{copy_id}. The edit form
// posts every field of the copy, and its edition if the book has several.
func (s *Web) updateCopy(w http.ResponseWriter, r *http.Request) {
	bookID, copyID, ok := s.bookCopy(w, r)
	if !ok {
		return
	}
	form := readCopyForm(r.PostForm)
	u, _ := auth.UserFrom(r.Context())
	patch := library.CopyPatch{
		Format: &form.Format, Condition: &form.Condition, Signed: &form.Signed,
		AcquiredOn: &form.AcquiredOn, Notes: &form.Notes,
	}
	if form.Edition != "" {
		edition, _ := routing.ParseID(form.Edition) // 0 is reported as invalid
		patch.BookID = &edition
	}
	_, err := s.lib.UpdateCopy(r.Context(), u.ID, copyID, patch)
	var verr *library.ValidationError
	if errors.As(err, &verr) {
		data, ok := s.loadBook(w, r, bookID)
		if !ok {
			return
		}
		for i := range data.CopyViews {
			if data.CopyViews[i].ID == copyID {
				data.CopyViews[i].Form = form
				data.CopyViews[i].Errors = fieldErrors{verr.Field: fieldSentence(verr.Field, verr.Message)}
			}
		}
		s.bookFormError(w, r, data, "copies")
		return
	}
	if err != nil {
		s.libraryErr(w, r, err)
		return
	}
	s.afterBookPost(w, r, bookID, "copies-changed")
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
	if !isFragment(r) {
		http.Redirect(w, r, bookPageURL(r, bookID, "copy-deleted"), http.StatusSeeOther)
		return
	}
	s.afterBookPost(w, r, bookID, "copies-changed")
}
