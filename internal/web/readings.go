// The list of readings on the book page: POST /books/{id}/readings,
// /books/{id}/readings/{reading_id}[/delete] and /books/{id}/read-again.

package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/library"
)

// readingView is one form for the dates of a reading: one in the list
// (ID > 0), or the one that adds a reading (ID 0).
type readingView struct {
	BookID int64
	ID     int64
	Prefix string // makes the form's element ids unique
	Name   string // the stored dates, "3 May 2025 to 1 June 2025"
	Form   library.ReadingDates
	Errors fieldErrors
	Open   bool // show the form, not only the name
	// FinishHint says that the status is changed apart from the finish date.
	FinishHint bool
}

func newReadingView(bookID int64, r library.Reading) readingView {
	v := readingView{BookID: bookID, ID: r.ID, Prefix: "new-reading", Name: readingName(r.ReadingDates), Form: r.ReadingDates}
	if r.ID != 0 {
		v.Prefix = fmt.Sprintf("reading-%d", r.ID)
	}
	return v
}

// readingViews are the forms for every reading of an entry. One that isn't
// finished is open while the user is reading the book, to fill in the finish
// date. So is saved, the one that was just saved, to show that it was. The
// newest has the hint about finishing.
func readingViews(bookID, saved int64, d library.Detail) []readingView {
	views := make([]readingView, 0, len(d.Readings))
	for i, r := range d.Readings {
		v := newReadingView(bookID, r)
		v.Open = r.ID == saved || d.Status == library.StatusReading && r.StartedOn != "" && r.FinishedOn == ""
		v.FinishHint = i == 0 && d.Status == library.StatusReading
		views = append(views, v)
	}
	return views
}

// readingName says when a reading was, for people to read.
func readingName(d library.ReadingDates) string {
	started, finished := dateText(d.StartedOn), dateText(d.FinishedOn)
	switch {
	case started == "" && finished == "":
		return "Dates not recorded"
	case finished == "":
		return "Started " + started
	case started == "":
		return "Finished " + finished
	case started == finished:
		return started
	}
	return started + " to " + finished
}

// dateText turns a YYYY-MM-DD date into "4 May 2025", and "" into "".
func dateText(date string) string {
	t, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return date
	}
	return t.Format("2 January 2006")
}

func readReadingForm(f url.Values) library.ReadingDates {
	return library.ReadingDates{StartedOn: f.Get("started_on"), FinishedOn: f.Get("finished_on")}
}

// addReading serves POST /books/{id}/readings. It adds the book to the
// library if it isn't there. The status stays as it is.
func (s *Web) addReading(w http.ResponseWriter, r *http.Request) {
	id, ok := s.readBookForm(w, r)
	if !ok {
		return
	}
	dates := readReadingForm(r.PostForm)
	u, _ := auth.UserFrom(r.Context())
	_, err := s.lib.AddReading(r.Context(), u.ID, id, dates)
	s.afterReading(w, r, id, 0, dates, err)
}

// updateReading serves POST /books/{id}/readings/{reading_id}. The form
// posts both dates.
func (s *Web) updateReading(w http.ResponseWriter, r *http.Request) {
	bookID, readingID, ok := s.bookReading(w, r)
	if !ok {
		return
	}
	dates := readReadingForm(r.PostForm)
	u, _ := auth.UserFrom(r.Context())
	_, err := s.lib.UpdateReading(r.Context(), u.ID, readingID, dates)
	s.afterReading(w, r, bookID, readingID, dates, err)
}

// deleteReading serves POST /books/{id}/readings/{reading_id}/delete. The
// book stays in the library, with its status.
func (s *Web) deleteReading(w http.ResponseWriter, r *http.Request) {
	bookID, readingID, ok := s.bookReading(w, r)
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	err := s.lib.DeleteReading(r.Context(), u.ID, readingID)
	if err == nil && !isFragment(r) {
		http.Redirect(w, r, bookPageURL(r, bookID, "reading-deleted"), http.StatusSeeOther)
		return
	}
	s.afterReading(w, r, bookID, readingID, library.ReadingDates{}, err)
}

// readAgain serves POST /books/{id}/read-again.
func (s *Web) readAgain(w http.ResponseWriter, r *http.Request) {
	id, ok := s.readBookForm(w, r)
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := s.lib.ReadAgain(r.Context(), u.ID, id); err != nil {
		s.libraryErr(w, r, err)
		return
	}
	s.afterBookPost(w, r, id, "entry-changed")
}

// bookReading reads the book and reading ids of a request under
// /books/{id}/readings/{reading_id} and checks that it is the user's reading
// of that book, in any edition. It writes the 404 page and returns false if
// not.
func (s *Web) bookReading(w http.ResponseWriter, r *http.Request) (bookID, readingID int64, ok bool) {
	if bookID, ok = s.readBookForm(w, r); !ok {
		return 0, 0, false
	}
	if readingID, ok = s.pathID(w, r, "reading_id"); !ok {
		return 0, 0, false
	}
	u, _ := auth.UserFrom(r.Context())
	d, err := s.lib.Get(r.Context(), u.ID, bookID)
	if err == nil && !slices.ContainsFunc(d.Readings, func(r library.Reading) bool { return r.ID == readingID }) {
		err = library.ErrReadingNotFound
	}
	if err != nil {
		s.libraryErr(w, r, err)
		return 0, 0, false
	}
	return bookID, readingID, true
}

// afterReading answers a form for the dates of a reading, or of a new one
// (readingID 0), given how the change went. If a date was wrong, the form
// comes back with what was typed.
func (s *Web) afterReading(w http.ResponseWriter, r *http.Request, bookID, readingID int64, typed library.ReadingDates, err error) {
	var verr *library.ValidationError
	switch {
	case err == nil:
		s.afterBookPost(w, r, bookID, "entry")
		return
	case !errors.As(err, &verr):
		s.libraryErr(w, r, err)
		return
	}
	data, ok := s.loadBook(w, r, bookID)
	if !ok {
		return
	}
	v := &data.NewReading
	if i := slices.IndexFunc(data.Readings, func(v readingView) bool { return v.ID == readingID }); i >= 0 {
		v = &data.Readings[i]
	}
	v.Form, v.Open = typed, true
	v.Errors = fieldErrors{verr.Field: fieldSentence(verr.Field, verr.Message)}
	s.bookFormError(w, r, data, "entry")
}
