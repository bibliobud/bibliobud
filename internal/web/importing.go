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
	Error   string // why the upload failed, or ""
	Result  *importer.Result
	Label   string // the imported source's label, with Result
	Partial bool   // the import stopped part-way; Error says why
}

// importPage serves GET /import and GET /import/{source}: the upload form.
func (s *Web) importPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, "import", importData{Sources: s.imp.Sources()})
}

// importUpload serves POST /import/{source}: a multipart form with the
// export in "file". It renders the counts and row errors, or the form
// again with what went wrong.
func (s *Web) importUpload(w http.ResponseWriter, r *http.Request) {
	src, ok := s.imp.Source(r.PathValue("source"))
	if !ok {
		s.notFound(w, r)
		return
	}
	u, _ := auth.UserFrom(r.Context())
	res, err := s.imp.ImportUpload(w, r, u.ID, src)

	data := importData{Sources: s.imp.Sources()}
	status := http.StatusOK
	var tooLarge *http.MaxBytesError
	var badFile *importer.FormatError
	switch {
	case err == nil:
		data.Result, data.Label = &res, src.Label
	case errors.Is(err, context.Canceled):
		return // the browser went away; rows applied so far stay
	case deadline.Expired(err):
		status = http.StatusRequestTimeout
		data.Error = "The upload took too long. Try again on a faster connection."
	case errors.As(err, &tooLarge):
		status = http.StatusRequestEntityTooLarge
		data.Error = fmt.Sprintf("The file is too large: the limit is %d MiB.", importer.MaxUpload>>20)
	case errors.Is(err, importer.ErrInvalidUpload):
		status = http.StatusBadRequest
		data.Error = "Choose an export file to upload."
	case errors.As(err, &badFile):
		status = http.StatusUnprocessableEntity
		data.Error = "Can't import this file from " + src.Label + ": " + badFile.Error()
	case res.Applied() > 0:
		// Stopped part-way: show the rows it saved with the error.
		s.log.Error("import stopped part-way", "rows_applied", res.Applied(), "err", err)
		status = http.StatusInternalServerError
		data.Result, data.Label, data.Partial = &res, src.Label, true
		data.Error = "Something went wrong on our side part-way through the import." +
			" The rows counted above are saved; importing the file again is safe."
	default:
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, status, "import", data)
}
