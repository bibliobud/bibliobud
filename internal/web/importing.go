package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/deadline"
	"github.com/bibliobud/bibliobud/internal/importer"
)

// importData is the data of the import page.
type importData struct {
	Sources []importer.Source
	Source  string // the selected source
	Error   string // why the upload failed, or ""
	Result  *importer.Result
	Label   string // the imported source's label, with Result
}

// importPage serves GET /import: the upload form.
func (s *Web) importPage(w http.ResponseWriter, r *http.Request) {
	data := importData{Sources: s.imp.Sources()}
	if len(data.Sources) > 0 {
		data.Source = data.Sources[0].Name
	}
	s.render(w, r, http.StatusOK, "import", data)
}

// importUpload serves POST /import: a multipart form with "source"
// before "file". It renders the counts and row errors, or the form again
// with what went wrong.
func (s *Web) importUpload(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	data := importData{Sources: s.imp.Sources()}
	fail := func(status int, msg string) {
		if data.Source == "" && len(data.Sources) > 0 {
			data.Source = data.Sources[0].Name
		}
		data.Error = msg
		s.render(w, r, status, "import", data)
	}
	tooLarge := fmt.Sprintf("The file is too large: the limit is %d MiB.", importer.MaxUpload>>20)
	const tooSlow = "The upload took too long. Try again on a faster connection."

	deadline.Upload(w, r)
	r.Body = http.MaxBytesReader(w, r.Body, importer.MaxUpload)
	var maxErr *http.MaxBytesError
	up, err := importer.ReadUpload(r, "file")
	if deadline.Expired(err) {
		fail(http.StatusRequestTimeout, tooSlow)
		return
	}
	if errors.As(err, &maxErr) {
		fail(http.StatusRequestEntityTooLarge, tooLarge)
		return
	}
	if err != nil {
		fail(http.StatusBadRequest, "Choose an export file to upload.")
		return
	}
	data.Source = up.Fields["source"]
	src, ok := s.imp.Source(data.Source)
	if !ok {
		fail(http.StatusUnprocessableEntity, "Choose where the file comes from.")
		return
	}
	res, err := s.imp.Import(r.Context(), u.ID, src.Name, up.File)
	var format *importer.FormatError
	switch {
	case errors.Is(err, context.Canceled):
		return // the browser went away; rows applied so far stay
	case deadline.Expired(err):
		fail(http.StatusRequestTimeout, tooSlow)
		return
	case errors.As(err, &maxErr):
		fail(http.StatusRequestEntityTooLarge, tooLarge)
		return
	case errors.As(err, &format):
		fail(http.StatusUnprocessableEntity, "Can't import this file from "+src.Label+": "+format.Message)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	data.Result, data.Label = &res, src.Label
	s.render(w, r, http.StatusOK, "import", data)
}
