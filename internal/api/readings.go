package api

import (
	"net/http"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/library"
)

// readingJSON is one time the user read a book. Both dates can be null.
type readingJSON struct {
	ID         int64   `json:"id"`
	StartedOn  *string `json:"started_on"`
	FinishedOn *string `json:"finished_on"`
}

func newReadingJSON(r library.Reading) readingJSON {
	return readingJSON{ID: r.ID, StartedOn: orNull(r.StartedOn), FinishedOn: orNull(r.FinishedOn)}
}

func newReadingsJSON(readings []library.Reading) []readingJSON {
	out := make([]readingJSON, 0, len(readings))
	for _, r := range readings {
		out = append(out, newReadingJSON(r))
	}
	return out
}

// readingRequest is the body of the two routes that write a reading. An
// omitted or null date means that it isn't known.
type readingRequest struct {
	StartedOn  *string `json:"started_on"`
	FinishedOn *string `json:"finished_on"`
}

// readReading reads a readingRequest. On failure it writes the error and
// returns false.
func (a *API) readReading(w http.ResponseWriter, r *http.Request) (library.ReadingDates, bool) {
	var req readingRequest
	if !a.decodeJSON(w, r, &req) || !a.checkReadingDates(w, req.StartedOn, req.FinishedOn) {
		return library.ReadingDates{}, false
	}
	return library.ReadingDates{StartedOn: deref(req.StartedOn), FinishedOn: deref(req.FinishedOn)}, true
}

// checkReadingDates refuses "" as a date: null is the way to say "no date".
// The library checks the rest.
func (a *API) checkReadingDates(w http.ResponseWriter, started, finished *string) bool {
	for _, d := range []struct {
		name string
		date *string
	}{{"started_on", started}, {"finished_on", finished}} {
		if d.date != nil && *d.date == "" {
			a.writeError(w, http.StatusUnprocessableEntity, "invalid_field", d.name+" must be a YYYY-MM-DD date, or null")
			return false
		}
	}
	return true
}

// addReading handles POST /library/{book_id}/readings: record a time you
// read the book. The book is added to the library first if it isn't there.
// Its status stays as it is. If a time with the same dates is there already,
// the answer is that one.
//
//	POST /api/v1/library/42/readings
//	{"started_on": "2024-01-02", "finished_on": "2024-02-01"}
//
//	201 Created
//	{"id": 7, "started_on": "2024-01-02", "finished_on": "2024-02-01"}
func (a *API) addReading(w http.ResponseWriter, r *http.Request) {
	bookID, ok := a.pathID(w, r, "book_id")
	if !ok {
		return
	}
	dates, ok := a.readReading(w, r)
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	reading, err := a.lib.AddReading(r.Context(), u.ID, bookID, dates)
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusCreated, newReadingJSON(reading))
}

// putReading handles PUT /readings/{id}: set both dates. An omitted or null
// date is cleared.
//
//	PUT /api/v1/readings/7
//	{"started_on": "2024-01-02", "finished_on": null}
//
//	200 OK, with the reading
func (a *API) putReading(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathID(w, r, "id")
	if !ok {
		return
	}
	dates, ok := a.readReading(w, r)
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	reading, err := a.lib.UpdateReading(r.Context(), u.ID, id, dates)
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusOK, newReadingJSON(reading))
}

// deleteReading handles DELETE /readings/{id}. The book stays in the
// library, with its status. 204 No Content.
func (a *API) deleteReading(w http.ResponseWriter, r *http.Request) {
	id, ok := a.pathID(w, r, "id")
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := a.lib.DeleteReading(r.Context(), u.ID, id); err != nil {
		a.libraryError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
