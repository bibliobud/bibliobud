package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/library"
)

// maxJSONBody bounds JSON request bodies.
const maxJSONBody = 64 << 10

// entryJSON is one book in the user's library.
type entryJSON struct {
	Book       bookJSON  `json:"book"`
	Status     *string   `json:"status"`
	Rating     *int      `json:"rating"`
	StartedOn  *string   `json:"started_on"`
	FinishedOn *string   `json:"finished_on"`
	Notes      string    `json:"notes"`
	AddedAt    time.Time `json:"added_at"`
	Owned      bool      `json:"owned"`
	CopyCount  int       `json:"copy_count"`
}

// detailJSON is an entry with its copies, shelves and tags.
type detailJSON struct {
	entryJSON
	Copies  []copyJSON `json:"copies"`
	Shelves []refJSON  `json:"shelves"`
	Tags    []refJSON  `json:"tags"`
}

type refJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type copyJSON struct {
	ID         int64   `json:"id"`
	BookID     int64   `json:"book_id"`
	Format     string  `json:"format"`
	Condition  string  `json:"condition"`
	Signed     bool    `json:"signed"`
	AcquiredOn *string `json:"acquired_on"`
	Notes      string  `json:"notes"`
}

// orNull returns nil for the zero value, else a pointer to v.
func orNull[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

func newEntryJSON(e library.Entry) entryJSON {
	return entryJSON{
		Book: newBookJSON(e.Book), Status: orNull(string(e.Status)), Rating: orNull(e.Rating),
		StartedOn: orNull(e.StartedOn), FinishedOn: orNull(e.FinishedOn), Notes: e.Notes,
		AddedAt: e.AddedAt, Owned: e.Owned(), CopyCount: e.CopyCount,
	}
}

func newCopyJSON(c library.Copy) copyJSON {
	return copyJSON{
		ID: c.ID, BookID: c.BookID, Format: c.Format, Condition: c.Condition,
		Signed: c.Signed, AcquiredOn: orNull(c.AcquiredOn), Notes: c.Notes,
	}
}

func newRefsJSON(refs []library.Ref) []refJSON {
	out := make([]refJSON, 0, len(refs))
	for _, r := range refs {
		out = append(out, refJSON{ID: r.ID, Name: r.Name})
	}
	return out
}

func newDetailJSON(d library.Detail) detailJSON {
	copies := make([]copyJSON, 0, len(d.Copies))
	for _, c := range d.Copies {
		copies = append(copies, newCopyJSON(c))
	}
	return detailJSON{
		entryJSON: newEntryJSON(d.Entry), Copies: copies,
		Shelves: newRefsJSON(d.Shelves), Tags: newRefsJSON(d.Tags),
	}
}

// decodeJSON reads a JSON object of at most maxJSONBody bytes into v,
// rejecting unknown fields and trailing data. An empty body is an empty
// object. On failure it writes a 413 request_too_large or 400
// invalid_json response and returns false.
func (a *API) decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == io.EOF {
		return true // no body: every field omitted
	}
	if err == nil {
		if _, terr := dec.Token(); terr != io.EOF {
			err = terr
			if err == nil {
				err = errors.New("unexpected data after the JSON object")
			}
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		a.writeError(w, http.StatusRequestEntityTooLarge, "request_too_large",
			"body must be at most "+strconv.Itoa(maxJSONBody)+" bytes")
		return false
	}
	if err != nil {
		a.writeError(w, http.StatusBadRequest, "invalid_json", "body must be a JSON object of the documented shape: "+err.Error())
		return false
	}
	return true
}

// libraryError writes the response for an error from the library package.
func (a *API) libraryError(w http.ResponseWriter, r *http.Request, err error) {
	var verr *library.ValidationError
	switch {
	case errors.As(err, &verr):
		a.writeError(w, http.StatusUnprocessableEntity, "invalid_field", verr.Field+" "+verr.Message)
	case errors.Is(err, library.ErrBookNotFound):
		a.writeError(w, http.StatusNotFound, "book_not_found", "no book has this id")
	case errors.Is(err, library.ErrNotInLibrary):
		a.writeError(w, http.StatusNotFound, "not_in_library", "this book is not in your library")
	case errors.Is(err, library.ErrCopyNotFound):
		a.writeError(w, http.StatusNotFound, "copy_not_found", "you have no copy with this id")
	case errors.Is(err, library.ErrShelfNotFound):
		a.writeError(w, http.StatusNotFound, "shelf_not_found", "you have no shelf with this id")
	case errors.Is(err, library.ErrTagNotFound):
		a.writeError(w, http.StatusNotFound, "tag_not_found", "you have no tag with this id")
	case errors.Is(err, library.ErrShelfExists):
		a.writeError(w, http.StatusConflict, "shelf_exists", "you already have a shelf with this name (ignoring case)")
	case errors.Is(err, library.ErrTagExists):
		a.writeError(w, http.StatusConflict, "tag_exists", "you already have a tag with this name (ignoring case)")
	case errors.Is(err, library.ErrInvalidCursor):
		a.writeError(w, http.StatusBadRequest, "invalid_cursor", "cursor must be a next_cursor value from a previous page")
	default:
		a.serverError(w, r, err)
	}
}

// listLibrary handles GET /library?status=&shelf=&tag=&cursor=&limit=.
//
//	GET /api/v1/library?status=reading&limit=2
//
//	200 OK
//	{"items": [{"book": {...}, "status": "reading", ...}], "next_cursor": "MjAy..."}
//
// Entries come newest first. status is wanted, reading, read, dnf, or
// none for entries without a status. shelf and tag are ids of your shelf
// and tag; filters combine (AND). limit is 1 to 200 (default 50). Pass
// next_cursor back as cursor for the next page, with the same filters; it
// is null on the last page.
//
//	GET /api/v1/library?shelf=3&tag=5&status=read
func (a *API) listLibrary(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	q := r.URL.Query()
	opts := library.ListOptions{Status: q.Get("status"), Cursor: q.Get("cursor")}
	for _, f := range []struct {
		name string
		dst  *int64
	}{{"shelf", &opts.Shelf}, {"tag", &opts.Tag}} {
		if !q.Has(f.name) {
			continue
		}
		raw := q.Get(f.name)
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != raw {
			a.writeError(w, http.StatusBadRequest, "invalid_"+f.name, f.name+" must be a positive integer id")
			return
		}
		*f.dst = id
	}
	// "status=" with no value is a mistake, not "all".
	if q.Has("status") && opts.Status == "" {
		a.writeError(w, http.StatusBadRequest, "invalid_status", "status must be wanted, reading, read, dnf or none")
		return
	}
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > library.MaxLimit {
			a.writeError(w, http.StatusBadRequest, "invalid_limit", "limit must be a whole number from 1 to "+strconv.Itoa(library.MaxLimit))
			return
		}
		opts.Limit = n
	}
	items, next, err := a.lib.List(r.Context(), u.ID, opts)
	var verr *library.ValidationError
	if errors.As(err, &verr) && verr.Field == "status" {
		a.writeError(w, http.StatusBadRequest, "invalid_status", "status must be wanted, reading, read, dnf or none")
		return
	}
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	out := make([]entryJSON, 0, len(items))
	for _, e := range items {
		out = append(out, newEntryJSON(e))
	}
	a.writeJSON(w, http.StatusOK, newList(out, next))
}

// getEntry handles GET /library/{book_id}: the entry with copies, shelves
// and tags.
//
//	200 OK
//	{"book": {...}, "status": "read", "rating": 4, ..., "owned": true,
//	 "copy_count": 1, "copies": [{...}], "shelves": [], "tags": []}
func (a *API) getEntry(w http.ResponseWriter, r *http.Request) {
	bookID, ok := a.pathID(w, r, "book_id")
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	d, err := a.lib.Get(r.Context(), u.ID, bookID)
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusOK, newDetailJSON(d))
}

// entryRequest is the body of PUT /library/{book_id}. Every field is
// optional, and an omitted or null field is cleared.
type entryRequest struct {
	Status     *string `json:"status"`
	Rating     *int    `json:"rating"`
	StartedOn  *string `json:"started_on"`
	FinishedOn *string `json:"finished_on"`
	Notes      *string `json:"notes"`
}

// putEntry handles PUT /library/{book_id}: add the book to the library
// if it isn't there, and set its status, rating, dates and notes. It
// replaces all five: an omitted or null field is cleared.
//
//	PUT /api/v1/library/42
//	{"status": "read", "rating": 4, "started_on": "2024-01-02",
//	 "finished_on": "2024-02-01", "notes": "loved it"}
//
//	201 Created (the book was added) or 200 OK, with the entry
func (a *API) putEntry(w http.ResponseWriter, r *http.Request) {
	bookID, ok := a.pathID(w, r, "book_id")
	if !ok {
		return
	}
	var req entryRequest
	if !a.decodeJSON(w, r, &req) {
		return
	}
	// null clears; "" and 0 are not the way to say "none".
	if req.Status != nil && *req.Status == "" {
		a.writeError(w, http.StatusUnprocessableEntity, "invalid_field", "status must be wanted, reading, read, dnf or null")
		return
	}
	if req.Rating != nil && *req.Rating == 0 {
		a.writeError(w, http.StatusUnprocessableEntity, "invalid_field", "rating must be a whole number from 1 to 5, or null")
		return
	}
	status := library.Status(deref(req.Status))
	rating := deref(req.Rating)
	started, finished, notes := deref(req.StartedOn), deref(req.FinishedOn), deref(req.Notes)
	u, _ := auth.UserFrom(r.Context())
	e, created, err := a.lib.Update(r.Context(), u.ID, bookID, library.Patch{
		Status: &status, Rating: &rating, StartedOn: &started, FinishedOn: &finished, Notes: &notes,
	})
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	code := http.StatusOK
	if created {
		code = http.StatusCreated
	}
	a.writeJSON(w, code, newEntryJSON(e))
}

func deref[T any](p *T) T {
	var v T
	if p != nil {
		v = *p
	}
	return v
}

// deleteEntry handles DELETE /library/{book_id}: remove the book from
// the library, with its copies, shelf entries and tags. 204 No Content.
func (a *API) deleteEntry(w http.ResponseWriter, r *http.Request) {
	bookID, ok := a.pathID(w, r, "book_id")
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := a.lib.Remove(r.Context(), u.ID, bookID); err != nil {
		a.libraryError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// copyRequest is the body of POST /library/{book_id}/copies.
type copyRequest struct {
	Format     string  `json:"format"`
	Condition  string  `json:"condition"`
	Signed     bool    `json:"signed"`
	AcquiredOn *string `json:"acquired_on"`
	Notes      string  `json:"notes"`
}

// addCopy handles POST /library/{book_id}/copies: record a copy you own.
// The book is added to the library first if it isn't there.
//
//	POST /api/v1/library/42/copies
//	{"format": "hardcover", "condition": "good", "signed": true,
//	 "acquired_on": "2020-05-01", "notes": "gift"}
//
//	201 Created
//	{"id": 7, "book_id": 42, "format": "hardcover", ...}
func (a *API) addCopy(w http.ResponseWriter, r *http.Request) {
	bookID, ok := a.pathID(w, r, "book_id")
	if !ok {
		return
	}
	var req copyRequest
	if !a.decodeJSON(w, r, &req) {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	c, err := a.lib.AddCopy(r.Context(), u.ID, bookID, library.CopyInput{
		Format: req.Format, Condition: req.Condition, Signed: req.Signed,
		AcquiredOn: deref(req.AcquiredOn), Notes: req.Notes,
	})
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusCreated, newCopyJSON(c))
}

// updateCopy handles PATCH /copies/{id}: change the fields present in the
// body; "acquired_on": null clears the date.
//
//	PATCH /api/v1/copies/7
//	{"signed": false, "acquired_on": null}
//
//	200 OK, with the copy
func (a *API) updateCopy(w http.ResponseWriter, r *http.Request) {
	copyID, ok := a.pathID(w, r, "id")
	if !ok {
		return
	}
	var fields map[string]json.RawMessage
	if !a.decodeJSON(w, r, &fields) {
		return
	}
	var p library.CopyPatch
	for name, raw := range fields {
		var err error
		switch name {
		case "format":
			p.Format = new(string)
			err = decodeField(raw, p.Format)
		case "condition":
			p.Condition = new(string)
			err = decodeField(raw, p.Condition)
		case "signed":
			p.Signed = new(bool)
			err = decodeField(raw, p.Signed)
		case "acquired_on":
			p.AcquiredOn = new(string)
			if !bytes.Equal(raw, []byte("null")) {
				err = decodeField(raw, p.AcquiredOn)
			}
		case "notes":
			p.Notes = new(string)
			err = decodeField(raw, p.Notes)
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
	c, err := a.lib.UpdateCopy(r.Context(), u.ID, copyID, p)
	if err != nil {
		a.libraryError(w, r, err)
		return
	}
	a.writeJSON(w, http.StatusOK, newCopyJSON(c))
}

// decodeField decodes one PATCH field. Only acquired_on may be null.
func decodeField(raw json.RawMessage, v any) error {
	if bytes.Equal(raw, []byte("null")) {
		return errors.New("null")
	}
	return json.Unmarshal(raw, v)
}

// deleteCopy handles DELETE /copies/{id}. The book stays in the library.
// 204 No Content.
func (a *API) deleteCopy(w http.ResponseWriter, r *http.Request) {
	copyID, ok := a.pathID(w, r, "id")
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if err := a.lib.DeleteCopy(r.Context(), u.ID, copyID); err != nil {
		a.libraryError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
